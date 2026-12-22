import http from 'k6/http';
import exec from 'k6/execution';
import { check, fail, sleep } from 'k6';
import { Counter, Rate, Trend } from 'k6/metrics';

const DISPATCH_BASE_URL = (__ENV.DISPATCH_BASE_URL || 'http://localhost:8081').replace(/\/$/, '');
const TICKET_BASE_URL = (__ENV.TICKET_BASE_URL || 'http://localhost:8082').replace(/\/$/, '');
const TRACKING_BASE_URL = (__ENV.TRACKING_BASE_URL || 'http://localhost:8083').replace(/\/$/, '');
const TRUCK_BASE_URL = (__ENV.TRUCK_BASE_URL || 'http://localhost:8084').replace(/\/$/, '');
const TOKEN = __ENV.TOKEN || '';

const CUSTOMER_COUNT = Number(__ENV.CUSTOMERS || 10);
const DRIVER_COUNT = Number(__ENV.DRIVERS || 10);
const JOB_COUNT = Number(__ENV.JOBS || 100);
const VUS = Number(__ENV.VUS || 10);
const TRACKING_VUS = Number(__ENV.TRACKING_VUS || Math.min(DRIVER_COUNT, 10));
const VALIDATE_TICKETS = (__ENV.VALIDATE_TICKETS || 'true').toLowerCase() !== 'false';
const SEND_TRACKING = (__ENV.SEND_TRACKING || 'true').toLowerCase() !== 'false';
const CREATE_TRUCKS = (__ENV.CREATE_TRUCKS || 'true').toLowerCase() !== 'false';
const UPLOAD_TICKET_PHOTO = (__ENV.UPLOAD_TICKET_PHOTO || 'true').toLowerCase() !== 'false';
const CLOSE_TICKETS = (__ENV.CLOSE_TICKETS || 'true').toLowerCase() !== 'false';
// Smoke-test the operator-driven onboarding endpoints (one driver + one
// customer) during setup. With auth off these create DB-only records
// (invite:null); with auth on they provision real Keycloak logins.
const ONBOARD_SMOKE = (__ENV.ONBOARD_SMOKE || 'true').toLowerCase() !== 'false';
const RUN_ID = __ENV.RUN_ID || `${Date.now()}`;

const DRIVING_DURATION_SECONDS = Number(__ENV.DRIVING_DURATION_SECONDS || 120); // 2 minutes driving simulation
const DRIVING_STEPS = 4; // Number of tracking pings during the drive

const INVOICE_BASE_URL = (__ENV.INVOICE_BASE_URL || 'http://localhost:8085').replace(/\/$/, '');
const PAYOUT_BASE_URL = (__ENV.PAYOUT_BASE_URL || 'http://localhost:8086').replace(/\/$/, '');

const BASE_LAT = Number(__ENV.BASE_LAT || 41.8781); // Chicago
const BASE_LNG = Number(__ENV.BASE_LNG || -87.6298);

const TRACKING_DURATION = __ENV.TRACKING_DURATION || '5m';
const TRACKING_PING_INTERVAL_SECONDS = Number(__ENV.TRACKING_PING_INTERVAL_SECONDS || 5);
const HTTP_TIMEOUT = __ENV.HTTP_TIMEOUT || '30s';

export const options = {
  scenarios: {
    end_to_end_ticket_lifecycle: {
      executor: 'shared-iterations',
      exec: 'ticketLifecycle',
      vus: VUS,
      iterations: JOB_COUNT,
      maxDuration: __ENV.MAX_DURATION || '30m', // Increased to accommodate driving duration
      gracefulStop: '30s',
    },
    background_tracking: {
      executor: 'constant-vus',
      exec: 'backgroundTracking',
      vus: SEND_TRACKING ? TRACKING_VUS : 0,
      duration: TRACKING_DURATION,
      gracefulStop: '30s',
      startTime: __ENV.TRACKING_START_TIME || '0s',
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.02'],
    http_req_duration: ['p(95)<1000', 'p(99)<2500'],
    job_create_success: ['rate>0.99'],
    job_assign_success: ['rate>0.99'],
    ticket_created_success: ['rate>0.98'],
    ticket_closed_success: ['rate>0.98'],
    ticket_photo_upload_success: ['rate>0.98'],
    ticket_poll_duration: ['p(95)<5000'],
    tracking_ping_success: ['rate>0.98'],
    truck_create_success: ['rate>0.99'],
    truck_allocate_success: ['rate>0.99'],
    invoice_verify_success: ['rate>0.98'],
    payout_verify_success: ['rate>0.98'],
    tracking_history_verify_success: ['rate>0.98'],
    onboard_success: ['rate>0.99'],
  },
};

const jobCreateSuccess = new Rate('job_create_success');
const jobAssignSuccess = new Rate('job_assign_success');
const ticketCreatedSuccess = new Rate('ticket_created_success');
const ticketClosedSuccess = new Rate('ticket_closed_success');
const ticketPhotoUploadSuccess = new Rate('ticket_photo_upload_success');
const trackingPingSuccess = new Rate('tracking_ping_success');
const truckCreateSuccess = new Rate('truck_create_success');
const truckAllocateSuccess = new Rate('truck_allocate_success');
const invoiceVerifySuccess = new Rate('invoice_verify_success');
const payoutVerifySuccess = new Rate('payout_verify_success');
const trackingHistoryVerifySuccess = new Rate('tracking_history_verify_success');
const onboardSuccess = new Rate('onboard_success');
const ticketPollDuration = new Trend('ticket_poll_duration');
const jobsCreated = new Counter('jobs_created');
const ticketsValidated = new Counter('tickets_validated');
const ticketsClosed = new Counter('tickets_closed');
const trackingPings = new Counter('tracking_pings');
const trucksCreated = new Counter('trucks_created');
const invoicesCreated = new Counter('invoices_created');
const payoutsCreated = new Counter('payouts_created');

// A real 1x1 PNG as a binary ArrayBuffer. It MUST be raw bytes (not a
// String.fromCharCode string — k6 UTF-8-encodes strings in multipart
// bodies, which corrupts the high bytes of the PNG signature and trips
// ticket-svc's magic-byte sniff with a 415). The leading \x89PNG bytes
// have to survive intact for http.DetectContentType to see "image/png".
const pngBytes = new Uint8Array([
  0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
  0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
  0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde, 0x00, 0x00, 0x00,
  0x0c, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
  0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb0, 0x00, 0x00, 0x00,
  0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
]).buffer;

function headers(contentType = 'application/json') {
  const h = {};
  if (contentType) {
    h['Content-Type'] = contentType;
  }
  if (TOKEN) {
    h.Authorization = `Bearer ${TOKEN}`;
  }
  return h;
}

function params(extraTags = {}, contentType = 'application/json') {
  return {
    headers: headers(contentType),
    tags: extraTags,
    timeout: HTTP_TIMEOUT,
  };
}

function parseJSON(res, label) {
  try {
    return res.json();
  } catch (err) {
    fail(`${label} returned invalid JSON: status=${res.status} body=${res.body}`);
  }
}

function postJSON(url, body, label) {
  const res = http.post(url, JSON.stringify(body), params({ endpoint: label }));
  return { res, json: res.status >= 200 && res.status < 300 ? parseJSON(res, label) : null };
}

function requireStatus(res, expected, label) {
  const ok = check(res, {
    [`${label} status is ${expected}`]: (r) => r.status === expected,
  });
  if (!ok) {
    fail(`${label} failed: expected=${expected} actual=${res.status} body=${res.body}`);
  }
}

function healthCheck(baseURL, name) {
  const res = http.get(`${baseURL}/healthz`, params({ endpoint: `${name}_healthz` }));
  requireStatus(res, 200, `${name} healthz`);
}

function createCustomer(i) {
  const { res, json } = postJSON(
    `${DISPATCH_BASE_URL}/customers`,
    { name: `k6-${RUN_ID}-customer-${String(i + 1).padStart(2, '0')}` },
    'create_customer',
  );
  requireStatus(res, 201, 'create customer');
  return json;
}

function createDriver(i) {
  const { res, json } = postJSON(
    `${DISPATCH_BASE_URL}/drivers`,
    { name: `k6-${RUN_ID}-driver-${String(i + 1).padStart(3, '0')}` },
    'create_driver',
  );
  requireStatus(res, 201, 'create driver');
  return json;
}

function createTruck(driver, i) {
  const location = `K6 yard bay ${String((i % 12) + 1).padStart(2, '0')}`;
  const payload = {
    name: `k6-${RUN_ID}-truck-${String(i + 1).padStart(3, '0')}`,
    type: i % 3 === 0 ? 'dump' : i % 3 === 1 ? 'flatbed' : 'box',
    status: 'available',
    location,
    driver_id: driver.id,
  };
  const { res, json } = postJSON(`${TRUCK_BASE_URL}/trucks`, payload, 'create_truck');
  const ok = res.status === 201 && json && json.id && json.driver_id === driver.id;
  truckCreateSuccess.add(ok);
  check(res, {
    'truck create returns 201': () => res.status === 201,
    'truck create allocates driver': () => Boolean(json && json.driver_id === driver.id),
  });
  if (!ok) {
    fail(`truck create failed: driver=${driver.id} status=${res.status} body=${res.body}`);
  }
  trucksCreated.add(1);
  return json;
}

function updateTruckStatus(truck, status) {
  const { res, json } = postJSON(`${TRUCK_BASE_URL}/trucks/${truck.id}/status`, { status }, 'update_truck_status');
  const ok = res.status === 200 && json && json.status === status;
  truckAllocateSuccess.add(ok);
  check(res, {
    [`truck status ${status} returns 200`]: () => res.status === 200,
    [`truck status is ${status}`]: () => Boolean(json && json.status === status),
  });
  if (!ok) {
    fail(`truck status failed: truck=${truck.id} status=${status} actual=${res.status} body=${res.body}`);
  }
  return json;
}

function createJob(data, iteration, purpose = 'delivery') {
  const customer = data.customers[iteration % data.customers.length];
  const route = routeFor(iteration);
  const scheduledAt = new Date(Date.now() + (iteration + 1) * 60000).toISOString();
  const payload = {
    customer_id: customer.id,
    pickup: `${route.pickupName} ${data.runId}-${iteration}`,
    dropoff: `${route.dropoffName} ${data.runId}-${iteration}`,
    pickup_lat: route.pickupLat,
    pickup_lng: route.pickupLng,
    dropoff_lat: route.dropoffLat,
    dropoff_lng: route.dropoffLng,
    scheduled_at: scheduledAt,
  };
  const { res, json } = postJSON(`${DISPATCH_BASE_URL}/jobs`, payload, `create_${purpose}_job`);
  const ok = res.status === 201 && json && json.id && json.customer_id === customer.id;
  jobCreateSuccess.add(ok);
  check(res, {
    'job create returns 201': () => res.status === 201,
    'job create returns an id': () => Boolean(json && json.id),
  });
  if (!ok) {
    fail(`job create failed: status=${res.status} body=${res.body}`);
  }
  jobsCreated.add(1);
  return json;
}

function assignJob(job, driver) {
  const { res, json } = postJSON(
    `${DISPATCH_BASE_URL}/jobs/${job.id}/assign`,
    { driver_id: driver.id },
    'assign_job',
  );
  const ok = res.status === 200 && json && json.driver_id === driver.id && json.status === 'offered';
  jobAssignSuccess.add(ok);
  check(res, {
    'job assign returns 200': () => res.status === 200,
    'job assign sets driver': () => Boolean(json && json.driver_id === driver.id),
    'job assign sets offered status': () => Boolean(json && json.status === 'offered'),
  });
  if (!ok) {
    fail(`job assign failed: job=${job.id} driver=${driver.id} status=${res.status} body=${res.body}`);
  }
  return json;
}

function acceptJob(job) {
  const { res, json } = postJSON(`${DISPATCH_BASE_URL}/jobs/${job.id}/accept`, {}, 'accept_job');
  const ok = res.status === 200 && json && json.status === 'accepted';
  check(res, {
    'job accept returns 200': () => res.status === 200,
    'job accept sets accepted status': () => Boolean(json && json.status === 'accepted'),
  });
  if (!ok) {
    fail(`job accept failed: job=${job.id} status=${res.status} body=${res.body}`);
  }
  return json;
}

function updateJobStatus(jobID, status) {
  const { res, json } = postJSON(`${DISPATCH_BASE_URL}/jobs/${jobID}/status`, { status }, 'update_job_status');
  const ok = res.status === 200 && json && json.status === status;
  check(res, {
    [`job status ${status} returns 200`]: () => res.status === 200,
    [`job status is ${status}`]: () => Boolean(json && json.status === status),
  });
  if (!ok) {
    fail(`job status failed: job=${jobID} status=${status} actual=${res.status} body=${res.body}`);
  }
  return json;
}

function sendTrackingPing(job, driver, iteration, progress = 0) {
  const route = routeFor(iteration);
  const payload = {
    job_id: job.id,
    driver_id: driver.id,
    latitude: route.pickupLat + (route.dropoffLat - route.pickupLat) * progress,
    longitude: route.pickupLng + (route.dropoffLng - route.pickupLng) * progress,
    accuracy: 6 + (iteration % 4),
    heading: (45 + iteration + Math.round(progress * 180)) % 360,
    speed: progress >= 1 ? 0 : 28 + (iteration % 18),
    pinged_at: new Date().toISOString(),
  };
  const res = http.post(`${TRACKING_BASE_URL}/tracking/ping`, JSON.stringify(payload), params({ endpoint: 'tracking_ping' }));
  const ok = res.status === 201;
  trackingPingSuccess.add(ok);
  trackingPings.add(ok ? 1 : 0);
  check(res, {
    'tracking ping returns 201': (r) => r.status === 201,
  });
  if (!ok && (__ENV.FAIL_ON_TRACKING_ERROR || 'true').toLowerCase() !== 'false') {
    fail(`tracking ping failed: job=${job.id} driver=${driver.id} status=${res.status} body=${res.body}`);
  }
}

function findTicketForJob(jobID, driverID) {
  const started = Date.now();
  const deadline = started + Number(__ENV.TICKET_TIMEOUT_MS || 15000);

  while (Date.now() < deadline) {
    const res = http.get(`${TICKET_BASE_URL}/tickets?driver_id=${driverID}`, params({ endpoint: 'list_tickets_by_driver' }));
    if (res.status === 200) {
      const body = parseJSON(res, 'list tickets by driver');
      const ticket = (body.tickets || []).find((t) => t.job_id === jobID);
      if (ticket) {
        ticketPollDuration.add(Date.now() - started);
        ticketCreatedSuccess.add(true);
        ticketsValidated.add(1);
        return ticket;
      }
    }
    sleep(Number(__ENV.TICKET_POLL_INTERVAL_SECONDS || 0.5));
  }

  ticketPollDuration.add(Date.now() - started);
  ticketCreatedSuccess.add(false);
  fail(`ticket was not created for job=${jobID} driver=${driverID} within timeout`);
}

function validateTicket(ticket, job, driver) {
  const res = http.get(`${TICKET_BASE_URL}/tickets/${ticket.id}`, params({ endpoint: 'get_ticket' }));
  const json = res.status === 200 ? parseJSON(res, 'get ticket') : null;
  const found = json && (json.ticket || json);
  check(res, {
    'ticket get returns 200': () => res.status === 200,
    'ticket belongs to job': () => Boolean(found && found.job_id === job.id),
    'ticket belongs to driver': () => Boolean(found && found.driver_id === driver.id),
  });
  return found;
}

function uploadTicketPhoto(ticket, iteration) {
  if (!UPLOAD_TICKET_PHOTO) {
    return;
  }

  // ticket-svc gates ticket close on >= 2 photos (pickup + dropoff proof),
  // so upload both legs here.
  for (const leg of ['pickup', 'dropoff']) {
    const fileName = `ticket-${RUN_ID}-${iteration}-${leg}.png`;
    const body = { photo: http.file(pngBytes, fileName, 'image/png') };
    const res = http.post(`${TICKET_BASE_URL}/tickets/${ticket.id}/photo`, body, {
      headers: headers(null),
      tags: { endpoint: 'upload_ticket_photo' },
      timeout: HTTP_TIMEOUT,
    });
    const ok = res.status === 200;
    ticketPhotoUploadSuccess.add(ok);
    check(res, {
      'ticket photo upload returns 200': () => res.status === 200,
    });
    if (!ok) {
      fail(`ticket photo upload (${leg}) failed: ticket=${ticket.id} status=${res.status} body=${res.body}`);
    }
  }
}

function closeTicket(ticket, driver, truck, iteration) {
  if (!CLOSE_TICKETS) {
    return;
  }

  const notes = [
    `Run ${RUN_ID} simulated closeout`,
    `Driver ${driver.name || driver.id}`,
    `Truck ${truck ? truck.name || truck.id : 'not-created'}`,
    `Ticket ${ticket.id}`,
    `Load ${iteration + 1}: arrival, material delivery, customer signoff, and PNG proof captured.`,
  ].join(' | ');
  const { res, json } = postJSON(`${TICKET_BASE_URL}/tickets/${ticket.id}/complete`, { notes }, 'complete_ticket');
  const ok = res.status === 200 && json && json.status === 'completed' && json.notes === notes;
  ticketClosedSuccess.add(ok);
  check(res, {
    'ticket complete returns 200': () => res.status === 200,
    'ticket complete sets completed status': () => Boolean(json && json.status === 'completed'),
    'ticket complete writes details': () => Boolean(json && json.notes === notes),
  });
  if (!ok) {
    fail(`ticket close failed: ticket=${ticket.id} status=${res.status} body=${res.body}`);
  }
  ticketsClosed.add(1);
}

const DRAFT_TIMEOUT_MS = Number(__ENV.DRAFT_TIMEOUT_MS || 10000);
const DRAFT_POLL_SECONDS = Number(__ENV.DRAFT_POLL_SECONDS || 0.5);

// On jobs.completed, invoice-svc and payout-svc each auto-draft a record
// (their NATS consumers, deduped by UNIQUE(job_id)). The client does NOT
// create them — so we poll the list endpoints until the consumer-drafted
// record for this job appears, then assert its linkage. This mirrors the
// real flow (and scripts/stress100.sh); an explicit create would race the
// consumer and lose on the unique constraint.
function awaitAndVerifyInvoice(job, customer) {
  const deadline = Date.now() + DRAFT_TIMEOUT_MS;
  let inv = null;
  while (Date.now() < deadline && !inv) {
    const res = http.get(`${INVOICE_BASE_URL}/invoices?customer_id=${customer.id}`, params({ endpoint: 'list_invoices' }));
    if (res.status === 200) {
      inv = ((parseJSON(res, 'list invoices').items) || []).find((x) => x.job_id === job.id) || null;
    }
    if (!inv) sleep(DRAFT_POLL_SECONDS);
  }
  const ok = Boolean(inv && inv.customer_id === customer.id);
  invoiceVerifySuccess.add(ok);
  check(inv, {
    'invoice auto-drafted for job': () => Boolean(inv),
    'invoice links to correct customer': () => ok,
  });
  if (!ok) {
    fail(`invoice was not auto-drafted for job=${job.id} customer=${customer.id} within timeout`);
  }
  invoicesCreated.add(1);
}

function awaitAndVerifyPayout(job, driver) {
  const deadline = Date.now() + DRAFT_TIMEOUT_MS;
  let pay = null;
  while (Date.now() < deadline && !pay) {
    const res = http.get(`${PAYOUT_BASE_URL}/payouts?driver_id=${driver.id}`, params({ endpoint: 'list_payouts' }));
    if (res.status === 200) {
      pay = ((parseJSON(res, 'list payouts').items) || []).find((x) => x.job_id === job.id) || null;
    }
    if (!pay) sleep(DRAFT_POLL_SECONDS);
  }
  const ok = Boolean(pay && pay.driver_id === driver.id);
  payoutVerifySuccess.add(ok);
  check(pay, {
    'payout auto-drafted for job': () => Boolean(pay),
    'payout links to correct driver': () => ok,
  });
  if (!ok) {
    fail(`payout was not auto-drafted for job=${job.id} driver=${driver.id} within timeout`);
  }
  payoutsCreated.add(1);
}

function verifyTrackingHistory(jobID, expectedMinPings) {
  const res = http.get(`${TRACKING_BASE_URL}/tracking/history/${jobID}`, params({ endpoint: 'get_tracking_history' }));
  const json = res.status === 200 ? parseJSON(res, 'get tracking history') : null;
  const pings = json ? (json.history || json) : [];
  const ok = res.status === 200 && pings.length >= expectedMinPings;
  trackingHistoryVerifySuccess.add(ok);
  check(res, {
    'tracking history status is 200': () => res.status === 200,
    'tracking history has expected pings': () => pings.length >= expectedMinPings,
  });
  if (!ok) {
    fail(`tracking history verification failed: job=${jobID} expected=${expectedMinPings} actual=${pings.length}`);
  }
}

function seedTrackingJob(data, driver, iteration) {
  const job = createJob(data, iteration, 'tracking_seed');
  const offeredJob = assignJob(job, driver);
  const acceptedJob = acceptJob(offeredJob);
  const enRouteJob = updateJobStatus(acceptedJob.id, 'en_route');
  return enRouteJob;
}

// onboardSmoke exercises POST /{resource}/onboard once. It asserts the
// 201 + {<resource>, invite} envelope shape the admin SPA depends on. The
// `idKey` is "driver" or "customer" (the response wraps the record under
// that key). Returns nothing — purely a smoke assertion.
function onboardSmoke(resource, idKey) {
  const { res, json } = postJSON(
    `${DISPATCH_BASE_URL}/${resource}/onboard`,
    { name: `k6-${RUN_ID}-onboard-${idKey}`, email: `k6-${RUN_ID}-${idKey}@example.test` },
    `onboard_${idKey}`,
  );
  const record = json && json[idKey];
  const ok = res.status === 201 && Boolean(record && record.id) && ('invite' in (json || {}));
  onboardSuccess.add(ok);
  check(res, {
    [`onboard ${idKey} returns 201`]: () => res.status === 201,
    [`onboard ${idKey} returns the record + invite envelope`]: () => ok,
  });
  if (!ok) {
    fail(`onboard ${idKey} failed: status=${res.status} body=${res.body}`);
  }
}

export function setup() {
  healthCheck(DISPATCH_BASE_URL, 'dispatch');
  const probe = http.get(`${DISPATCH_BASE_URL}/customers`, { headers: headers() });
  if (probe.status === 401) {
    fail('401 from dispatch-svc: auth is on. Pass TOKEN; the fixed dev tokens work only when dev login is enabled.');
  }
  if (VALIDATE_TICKETS) {
    healthCheck(TICKET_BASE_URL, 'ticket');
  }
  if (SEND_TRACKING) {
    healthCheck(TRACKING_BASE_URL, 'tracking');
  }
  if (CREATE_TRUCKS) {
    healthCheck(TRUCK_BASE_URL, 'truck');
  }
  healthCheck(INVOICE_BASE_URL, 'invoice');
  healthCheck(PAYOUT_BASE_URL, 'payout');

  if (ONBOARD_SMOKE) {
    onboardSmoke('drivers', 'driver');
    onboardSmoke('customers', 'customer');
  }

  const customers = [];
  for (let i = 0; i < CUSTOMER_COUNT; i += 1) {
    customers.push(createCustomer(i));
  }

  const drivers = [];
  for (let i = 0; i < DRIVER_COUNT; i += 1) {
    drivers.push(createDriver(i));
  }

  const trucks = [];
  for (let i = 0; CREATE_TRUCKS && i < drivers.length; i += 1) {
    const truck = createTruck(drivers[i], i);
    trucks.push(updateTruckStatus(truck, 'in_use'));
  }

  const trackingJobs = [];
  for (let i = 0; SEND_TRACKING && i < drivers.length; i += 1) {
    const job = seedTrackingJob({ customers, runId: RUN_ID }, drivers[i], JOB_COUNT + i);
    trackingJobs.push(job);
    sendTrackingPing(job, drivers[i], JOB_COUNT + i, 0);
  }

  return { customers, drivers, trucks, trackingJobs, runId: RUN_ID };
}

export function ticketLifecycle(data) {
  const iteration = exec.scenario.iterationInTest;
  const driver = data.drivers[iteration % data.drivers.length];
  const truck = data.trucks && data.trucks.length > 0 ? data.trucks[iteration % data.trucks.length] : null;

  const job = createJob(data, iteration);
  const offeredJob = assignJob(job, driver);
  const acceptedJob = acceptJob(offeredJob);

  // --- Start Driving Phase ---
  const enRouteJob = updateJobStatus(acceptedJob.id, 'en_route');
  
  if (SEND_TRACKING) {
    // Simulate the drive with periodic pings
    const stepDuration = DRIVING_DURATION_SECONDS / DRIVING_STEPS;
    for (let step = 1; step <= DRIVING_STEPS; step++) {
      const progress = step / (DRIVING_STEPS + 1); // 0.2, 0.4, 0.6, 0.8
      sendTrackingPing(enRouteJob, driver, iteration, progress);
      sleep(stepDuration);
    }
  } else {
    sleep(DRIVING_DURATION_SECONDS);
  }

  const onSiteJob = updateJobStatus(enRouteJob.id, 'on_site');
  if (SEND_TRACKING) {
    sendTrackingPing(onSiteJob, driver, iteration, 0.9);
  }
  
  // Brief pause at the site
  sleep(2);

  const completedJob = updateJobStatus(onSiteJob.id, 'completed');
  if (SEND_TRACKING) {
    sendTrackingPing(completedJob, driver, iteration, 1.0);
  }

  if (VALIDATE_TICKETS) {
    const ticket = findTicketForJob(completedJob.id, driver.id);
    validateTicket(ticket, completedJob, driver);
    uploadTicketPhoto(ticket, iteration);
    closeTicket(ticket, driver, truck, iteration);
    validateTicket(ticket, completedJob, driver);

    // Invoice + payout are auto-drafted by the jobs.completed consumers —
    // poll for them and verify linkage (the client never creates them).
    const customer = data.customers[iteration % data.customers.length];
    awaitAndVerifyInvoice(completedJob, customer);
    awaitAndVerifyPayout(completedJob, driver);

    // Verify Tracking History (4 driving pings + 1 completion ping = 5)
    if (SEND_TRACKING) {
      verifyTrackingHistory(completedJob.id, 5);
    }
  }
}

export function backgroundTracking(data) {
  if (!SEND_TRACKING || !data.trackingJobs || data.trackingJobs.length === 0) {
    sleep(1);
    return;
  }

  const vuIndex = exec.vu.idInTest - 1;
  const iteration = exec.scenario.iterationInTest;
  const driverIndex = (vuIndex + iteration) % data.drivers.length;
  const driver = data.drivers[driverIndex];
  const job = data.trackingJobs[driverIndex % data.trackingJobs.length];
  const progress = ((iteration % 100) + 1) / 100;

  sendTrackingPing(job, driver, JOB_COUNT + driverIndex, progress);
  sleep(TRACKING_PING_INTERVAL_SECONDS);
}

// teardown drives the background-tracking seed jobs to completion so a run
// never leaves jobs dangling in en_route — after the test, every job is
// 'completed'. Best-effort: a teardown failure must not fail the run.
export function teardown(data) {
  if (!data || !data.trackingJobs || data.trackingJobs.length === 0) {
    return;
  }
  for (const job of data.trackingJobs) {
    if (!job || !job.id) continue;
    // en_route → on_site → completed (valid FSM path)
    const onSite = http.post(
      `${DISPATCH_BASE_URL}/jobs/${job.id}/status`,
      JSON.stringify({ status: 'on_site' }),
      params({ endpoint: 'teardown_on_site' }),
    );
    if (onSite.status === 200) {
      http.post(
        `${DISPATCH_BASE_URL}/jobs/${job.id}/status`,
        JSON.stringify({ status: 'completed' }),
        params({ endpoint: 'teardown_completed' }),
      );
    }
  }
}

export default ticketLifecycle;

function routeFor(iteration) {
  const baseLat = BASE_LAT + (iteration % 25) * 0.002;
  const baseLng = BASE_LNG - (iteration % 25) * 0.002;
  return {
    pickupName: 'North Yard',
    dropoffName: 'Job Site',
    pickupLat: roundCoord(baseLat),
    pickupLng: roundCoord(baseLng),
    dropoffLat: roundCoord(baseLat + 0.035 + (iteration % 7) * 0.001),
    dropoffLng: roundCoord(baseLng - 0.042 - (iteration % 5) * 0.001),
  };
}

function roundCoord(value) {
  return Math.round(value * 1000000) / 1000000;
}
