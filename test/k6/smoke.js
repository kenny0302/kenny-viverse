// Smoke test: one happy path through dev-login → post → home → follow.
// Runs in CI on every PR. Fails fast on any 5xx.
//
//   k6 run -e BASE_URL=http://localhost:8080 test/k6/smoke.js
import http from 'k6/http';
import { check, sleep, fail } from 'k6';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8080';

export const options = {
  vus: 1,
  iterations: 1,
  thresholds: {
    checks: ['rate==1.0'],
    http_req_failed: ['rate==0'],
  },
};

const headers = (tok) => ({ 'Content-Type': 'application/json', Authorization: `Bearer ${tok}` });

export default function () {
  // 1. dev login two users
  const a = login('alice', 'alice@plaza.local');
  const b = login('bob', 'bob@plaza.local');

  // 2. alice follows bob
  let r = http.post(`${BASE_URL}/api/v1/users/${b.account_id}/follow`, '{}', { headers: headers(a.access_token) });
  check(r, { 'follow ok': (x) => x.status === 200 });

  // 3. bob posts
  r = http.post(`${BASE_URL}/api/v1/posts`,
    JSON.stringify({ content: 'hello from bob', visibility: 'public' }),
    { headers: headers(b.access_token) });
  if (!check(r, { 'post 201': (x) => x.status === 201 })) fail(`bob post failed: ${r.status}`);

  sleep(2); // give NATS fanout time

  // 4. alice reads home — should see bob's post
  r = http.get(`${BASE_URL}/api/v1/timeline/home?limit=10`, { headers: headers(a.access_token) });
  if (!check(r, { 'home 200': (x) => x.status === 200 })) fail(`home read: ${r.status}`);
  const posts = r.json('posts') || [];
  check(r, { 'sees bob post': () => posts.some((p) => p.content.includes('hello from bob')) });
}

function login(username, email) {
  const r = http.post(`${BASE_URL}/api/v1/auth/dev/login`,
    JSON.stringify({ username, email, display_name: username }),
    { headers: { 'Content-Type': 'application/json' } });
  if (r.status !== 200) fail(`login ${username}: ${r.status} ${r.body}`);
  return r.json();
}
