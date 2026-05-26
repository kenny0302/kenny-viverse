// Read-side load test: GET /api/v1/timeline/home.
//
// SLO: 500 req/s sustained, p99 < 150ms (cache-hit path).
//
//   k6 run -e BASE_URL=http://localhost:8080 -e DEV_USERS=50 test/k6/read-load.js
//
// The setup hook seeds the world: dev-logs in N users, has half of them follow
// each other, and waits a couple seconds for timeline-svc to fan out so home
// timelines are non-empty.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend } from 'k6/metrics';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8080';
const DEV_USERS = parseInt(__ENV.DEV_USERS || '50', 10);

const homeLatency = new Trend('plaza_home_latency_ms', true);
const publicLatency = new Trend('plaza_public_latency_ms', true);

export const options = {
  stages: [
    { duration: '1m', target: 500 },
    { duration: '20m', target: 500 },
    { duration: '1m', target: 0 },
  ],
  thresholds: {
    plaza_home_latency_ms: ['p(99)<150', 'p(95)<80'],
    plaza_public_latency_ms: ['p(99)<150'],
    http_req_failed: ['rate<0.005'],
  },
};

export function setup() {
  const accounts = [];
  for (let i = 0; i < DEV_USERS; i++) {
    const r = http.post(`${BASE_URL}/api/v1/auth/dev/login`, JSON.stringify({
      username: `reader_${i}`,
      email: `reader_${i}@plaza.local`,
      display_name: `Reader ${i}`,
    }), { headers: { 'Content-Type': 'application/json' } });
    if (r.status !== 200) {
      throw new Error(`login ${i}: ${r.status}`);
    }
    accounts.push({ id: r.json('account_id'), token: r.json('access_token') });
  }
  // Cross-follow: each user follows the next 5.
  for (let i = 0; i < DEV_USERS; i++) {
    for (let k = 1; k <= 5; k++) {
      const tgt = accounts[(i + k) % DEV_USERS];
      const r = http.post(
        `${BASE_URL}/api/v1/users/${tgt.id}/follow`,
        '{}',
        {
          headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${accounts[i].token}`,
          },
        },
      );
      // 200/204/409 all fine.
      if (r.status >= 500) throw new Error(`follow err ${r.status}`);
    }
    // One seed post per user.
    http.post(`${BASE_URL}/api/v1/posts`, JSON.stringify({
      content: `seed post from reader_${i}`, visibility: 'public',
    }), {
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${accounts[i].token}` },
    });
  }
  return { accounts };
}

export default function (data) {
  const acc = data.accounts[Math.floor(Math.random() * data.accounts.length)];

  // 70% home, 30% public.
  if (Math.random() < 0.7) {
    const r = http.get(`${BASE_URL}/api/v1/timeline/home?limit=50`, {
      headers: { Authorization: `Bearer ${acc.token}` },
      tags: { endpoint: 'home' },
    });
    homeLatency.add(r.timings.duration);
    check(r, { 'home 200': (x) => x.status === 200 });
  } else {
    const r = http.get(`${BASE_URL}/api/v1/timeline/public?limit=50`, {
      tags: { endpoint: 'public' },
    });
    publicLatency.add(r.timings.duration);
    check(r, { 'public 200': (x) => x.status === 200 });
  }
  sleep(0.1 + Math.random() * 0.3);
}
