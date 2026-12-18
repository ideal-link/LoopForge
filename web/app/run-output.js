// Both Markdown renderers use the same project-authorized run URL.
globalThis.loopRunOutputURL = function(runId, value) {
  if (!runId || !value) return value;
  let path = String(value).trim().replace(/^(?:file:\/\/)?\/workspace\//i, '');
  if (!path || /^(?:[a-z][a-z\d+.-]*:|\/|#|\?)/i.test(path)) return value;
  const suffix = path.search(/[?#]/);
  const anchor = path.includes('#') ? path.slice(path.indexOf('#')) : '';
  if (suffix >= 0) path = path.slice(0, suffix);
  const parts = [];
  try {
    for (const raw of path.split('/')) {
      const part = decodeURIComponent(raw);
      if (!part || part === '.') continue;
      if (part === '..' || /[\\/\0]/.test(part)) return '#';
      parts.push(encodeURIComponent(part));
    }
  } catch { return '#'; }
  return parts.length ? '/api/runs/' + encodeURIComponent(runId) + '/outputs/' + parts.join('/') + anchor : '#';
};
