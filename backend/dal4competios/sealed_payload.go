package dal4competios

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/competios/backend/competios"
	"github.com/sneat-co/competios/backend/series"
)

// sealJSON encodes one single-document payload with the digest that openJSON
// verifies. It returns invalid for a value that is not valid or cannot be
// stored.
func sealJSON(value any, valid bool, maxBytes int, invalid error) (payload []byte, digest string, err error) {
	payload, err = json.Marshal(value)
	if err != nil || !valid || len(payload) > maxBytes {
		return nil, "", invalid
	}
	return payload, sha256Hex(payload), nil
}

// openJSON decodes a payload written by sealJSON and reports whether it is
// intact.
func openJSON(payload []byte, digest string, maxBytes int, target any) bool {
	return len(payload) <= maxBytes && sha256Hex(payload) == digest && json.Unmarshal(payload, target) == nil
}

// storeRecord writes one record, as dal.ReadwriteTransaction.Set does.
type storeRecord func(ctx context.Context, value record.Record) error

func inserting(tx dal.ReadwriteTransaction) storeRecord {
	return func(ctx context.Context, value record.Record) error { return tx.Insert(ctx, value) }
}

// storeEncoded writes a value into its record.
func storeEncoded[V, P any](ctx context.Context, store storeRecord, entry record.DataWithID[string, *P], encode func(V) (P, error), value V) error {
	persisted, err := encode(value)
	if err != nil {
		return err
	}
	*entry.Data = persisted
	return store(ctx, entry.Record)
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

// chunkedPayload is the manifest of a compressed payload that is spread over
// chunk documents.
type chunkedPayload struct {
	SchemaVersion int    `json:"schemaVersion" firestore:"schemaVersion"`
	Encoding      string `json:"encoding" firestore:"encoding"`
	ChunkCount    int    `json:"chunkCount" firestore:"chunkCount"`
	PayloadSize   int    `json:"payloadSize" firestore:"payloadSize"`
	PayloadSHA256 string `json:"payloadSHA256" firestore:"payloadSHA256"`
}

// chunkedFormat is the storage format of one kind of chunked aggregate.
type chunkedFormat struct {
	schemaVersion int
	chunkSize     int
	maxChunks     int
	maxJSONBytes  int
}

const chunkedPayloadEncoding = "json+gzip"

func (f chunkedFormat) seal(value any) (chunkedPayload, [][]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return chunkedPayload{}, nil, err
	}
	if len(raw) > f.maxJSONBytes {
		return chunkedPayload{}, nil, fmt.Errorf("JSON is %d bytes", len(raw))
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	// A bytes.Buffer accepts every write, so neither call can fail.
	_, _ = writer.Write(raw)
	_ = writer.Close()
	payload := compressed.Bytes()
	count := (len(payload) + f.chunkSize - 1) / f.chunkSize
	if count > f.maxChunks {
		return chunkedPayload{}, nil, fmt.Errorf("requires %d persistence chunks", count)
	}
	chunks := make([][]byte, count)
	for index := range chunks {
		start := index * f.chunkSize
		chunks[index] = bytes.Clone(payload[start:min(start+f.chunkSize, len(payload))])
	}
	return chunkedPayload{
		SchemaVersion: f.schemaVersion,
		Encoding:      chunkedPayloadEncoding,
		ChunkCount:    count,
		PayloadSize:   len(payload),
		PayloadSHA256: sha256Hex(payload),
	}, chunks, nil
}

func (f chunkedFormat) open(manifest chunkedPayload, chunks [][]byte, target any) error {
	if manifest.SchemaVersion != f.schemaVersion || manifest.Encoding != chunkedPayloadEncoding ||
		manifest.ChunkCount < 1 || manifest.ChunkCount > f.maxChunks || manifest.ChunkCount != len(chunks) {
		return errors.New("invalid persistence manifest")
	}
	for index, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > f.chunkSize || index < len(chunks)-1 && len(chunk) != f.chunkSize {
			return errors.New("invalid chunk")
		}
	}
	payload := bytes.Join(chunks, nil)
	if len(payload) != manifest.PayloadSize {
		return errors.New("payload size mismatch")
	}
	if sha256Hex(payload) != manifest.PayloadSHA256 {
		return errors.New("payload checksum mismatch")
	}
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("open compressed payload: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(reader, int64(f.maxJSONBytes)+1))
	if err != nil {
		return fmt.Errorf("decompress payload: %w", err)
	}
	if len(raw) > f.maxJSONBytes {
		return errors.New("decompressed payload is too large")
	}
	return json.Unmarshal(raw, target)
}

type persistedChunk struct {
	Data []byte `json:"data" firestore:"data"`
}

// recordGetter is the part of a transaction that the loaders need.
type recordGetter interface {
	Get(context.Context, record.Record) error
}

// getRequired reads a record and returns missing when it does not exist.
func getRequired(ctx context.Context, getter recordGetter, value record.Record, missing error) error {
	err := getter.Get(ctx, value)
	if record.IsNotFound(err) {
		return missing
	}
	return err
}

// requireAbsent returns taken when the record already exists.
func requireAbsent(ctx context.Context, getter recordGetter, value record.Record, taken error) error {
	exists, err := getOptional(ctx, getter, value)
	if exists {
		return taken
	}
	return err
}

// brokenBy reports the failure to load a record that another record depends on.
// A missing or invalid dependency is the caller's corruption error. A failure
// of the store itself is kept: Firestore retries a transaction only if it sees
// its own contention error, and an outage must not look like corrupt data.
func brokenBy(err, corrupt error) error {
	for _, invalid := range []error{
		record.ErrRecordNotFound, competios.ErrDraftNotFound, competios.ErrInvalidDraft, competios.ErrInvalidDraftCommand,
		competios.ErrCommandConflict, series.ErrInvalidSeries, series.ErrSeriesNotFound,
	} {
		if errors.Is(err, invalid) {
			return corrupt
		}
	}
	return err
}

func loadChunks(ctx context.Context, getter recordGetter, key func(index int) *record.Key, count int) ([][]byte, error) {
	chunks := make([][]byte, count)
	for index := range chunks {
		entry := record.NewDataWithID(fmt.Sprintf("%06d", index), key(index), new(persistedChunk))
		if err := getter.Get(ctx, entry.Record); err != nil {
			return nil, err
		}
		chunks[index] = entry.Data.Data
	}
	return chunks, nil
}

// chunkWrite stores the chunks of a payload in a transaction.
type chunkWrite struct {
	key    func(index int) *record.Key
	chunks [][]byte
	// previous is the chunk count of the payload that is replaced.
	previous int
	// The optional hooks are test seams around each physical write.
	before, after, beforeDelete func(index int) error
}

// at names the indexed write that a hook is called for.
func at(hook func(point string) error, point func(index int) string) func(index int) error {
	return func(index int) error { return hook(point(index)) }
}

func callHook(hook func(index int) error, index int) error {
	if hook == nil {
		return nil
	}
	return hook(index)
}

func (w chunkWrite) store(write func(record.Record) error) error {
	for index, data := range w.chunks {
		if err := callHook(w.before, index); err != nil {
			return err
		}
		chunk := record.NewDataWithID(fmt.Sprintf("%06d", index), w.key(index), &persistedChunk{Data: data})
		if err := write(chunk.Record); err != nil {
			return err
		}
		if err := callHook(w.after, index); err != nil {
			return err
		}
	}
	return nil
}

// insert stores the chunks of a new payload.
func (w chunkWrite) insert(ctx context.Context, tx dal.ReadwriteTransaction) error {
	return w.store(func(chunk record.Record) error { return tx.Insert(ctx, chunk) })
}

// set overwrites the chunks and deletes those that the payload has no longer.
func (w chunkWrite) set(ctx context.Context, tx dal.ReadwriteTransaction) error {
	if err := w.store(func(chunk record.Record) error { return tx.Set(ctx, chunk) }); err != nil {
		return err
	}
	for index := len(w.chunks); index < w.previous; index++ {
		if err := callHook(w.beforeDelete, index); err != nil {
			return err
		}
		if err := tx.Delete(ctx, w.key(index)); err != nil {
			return err
		}
	}
	return nil
}

// getOptional reads a record that may be missing and reports whether it exists.
func getOptional(ctx context.Context, getter recordGetter, value record.Record) (exists bool, err error) {
	if err := getter.Get(ctx, value); err != nil {
		if record.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// committed drops the result of a transaction that failed: an attempt that was
// rolled back may have set it.
func committed[T any](result T, err error) (T, error) {
	if err != nil {
		var none T
		return none, err
	}
	return result, nil
}
