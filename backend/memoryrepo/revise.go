package memoryrepo

// revise applies a caller's update to a private copy of a stored aggregate and
// returns the valid next revision, detached from anything the caller kept. The
// stored aggregate is untouched, so an error leaves nothing to undo.
func revise[Aggregate any](
	stored *Aggregate,
	clone func(*Aggregate) (*Aggregate, error),
	validate func(*Aggregate) error,
	update func(*Aggregate) error,
) (*Aggregate, error) {
	candidate, err := clone(stored)
	if err == nil {
		err = update(candidate)
	}
	if err == nil {
		err = validate(candidate)
	}
	if err != nil {
		return nil, err
	}
	return clone(candidate)
}
