// Write-side load test: POST /api/v1/posts.
//
// Goal: hit and sustain the SLO target of 50 TPS sustained writes with
// p99 < 300ms. Ramps from 0→50 over 1 min, holds 30 min, drains 1 min.
//
// Usage:
//   k6 run \
//     -e BASE_URL=http://localhost:8080 \
//     -e DEV_USERS=20 \
//     test/k6/write-load.js
//
// Each VU dev-logs-in once at the start, caches its access token, and posts
// for the duration of the test.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend, Counter } from 'k6/metrics';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8080';
const DEV_USERS = parseInt(__ENV.DEV_USERS || '20', 10);

const createLatency = new Trend('plaza_create_latency_ms', true);
const createErrors = new Counter('plaza_create_errors');

export const options = {
  stages: [
    { duration: '1m', target: 50 },
    { duration: '30m', target: 50 },
    { duration: '1m', target: 0 },
  ],
  thresholds: {
    plaza_create_latency_ms: ['p(99)<300', 'p(95)<150'],
    plaza_create_errors: ['count<10'],
    http_req_failed: ['rate<0.01'],
  },
};

export function setup() {
  // Dev-login a pool of users.
  const tokens = [];
  for (let i = 0; i < DEV_USERS; i++) {
    const resp = http.post(`${BASE_URL}/api/v1/auth/dev/login`, JSON.stringify({
      username: `loader_${i}`,
      email: `loader_${i}@plaza.local`,
      display_name: `Loader ${i}`,
    }), { headers: { 'Content-Type': 'application/json' } });
    if (resp.status !== 200) {
      throw new Error(`dev-login failed for user ${i}: ${resp.status} ${resp.body}`);
    }
    tokens.push(resp.json('access_token'));
  }
  return { tokens };
}

export default function (data) {
  const tok = data.tokens[Math.floor(Math.random() * data.tokens.length)];
  const body = JSON.stringify({
    content: `load-test ${__VU}/${__ITER} @${Date.now()}`,
    visibility: 'public',
  });
  const r = http.post(`${BASE_URL}/api/v1/posts`, body, {
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${tok}` },
    tags: { endpoint: 'create_post' },
  });
  createLatency.add(r.timings.duration);
  const ok = check(r, { 'status 201': (x) => x.status === 201 });
  if (!ok) createErrors.add(1);
  sleep(0.5 + Math.random() * 1.5);
}
