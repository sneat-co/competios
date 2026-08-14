const handler = (await import('../../frontend/dist/competios-web/server/server.mjs')).default;

function inlineExecutableScripts(html) {
  return [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)].filter(([, attributes, body]) => {
    if (/(?:^|\s)src\s*=/.test(attributes)) return false;
    if (/type\s*=\s*["']application\/json["']/i.test(attributes)) return false;
    return body.trim().length > 0;
  });
}

for (const [path, content] of [
  ['/tournament-formats', 'Five ways to run a tournament'],
  ['/tournament-formats/single-elimination', 'Show previous snapshot'],
]) {
  const response = await handler(new Request(`https://competios.com${path}`));
  const html = await response.text();
  if (response.status !== 200 || !html.includes(content) || !html.includes('ngh=')) {
    throw new Error(`Angular SSR regression: ${path} lacks status, content, controls, or hydration markers`);
  }
  if (/<style\b/i.test(html)) throw new Error(`Angular SSR CSP regression: ${path} emitted a <style> tag`);
  if (/\sstyle\s*=/i.test(html)) throw new Error(`Angular SSR CSP regression: ${path} emitted an inline style attribute`);
  const inline = inlineExecutableScripts(html);
  if (inline.length > 0) throw new Error(`Angular SSR CSP regression: ${path} emitted ${inline.length} inline executable script(s)`);
}
console.log('Angular SSR: meaningful hydrated HTML with no inline executable script or inline style');
