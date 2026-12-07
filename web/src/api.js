const jsonHeaders = { 'Content-Type': 'application/json' };

export async function apiRequest(path, { user, method = 'GET', body, signal } = {}) {
  const headers = {};
  if (body !== undefined) headers['Content-Type'] = jsonHeaders['Content-Type'];
  if (user) headers['X-User-Id'] = user;

  const response = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
  });

  const text = await response.text();
  let payload = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = { error: text };
    }
  }
  if (!response.ok) {
    const error = new Error(payload?.error || `请求失败（HTTP ${response.status}）`);
    error.status = response.status;
    error.code = payload?.code;
    throw error;
  }
  return payload;
}

export async function fetchHealth() {
  const response = await fetch('/health', { cache: 'no-store' });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}
