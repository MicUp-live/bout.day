import { randomId } from '../state/api.js';
// AppSync Events WebSocket client: one socket, one subscription, reconnect with backoff. Auth is either the public
// API key (spectators) or a role token checked by the appsync-auth Lambda (NSO and Head NSO consoles).
// AppSync sends a `ka` frame about every minute and states how long silence may last in connection_ack; this is the
// fallback when the ack omits it.
const DEFAULT_CONNECTION_TIMEOUT_MS = 300_000;
const HANDSHAKE_TIMEOUT_MS = 15_000;
// Spread reconnects ±30% so a venue's tablets do not all retry in the same instant after a Wi-Fi outage.
const reconnectDelay = (attempt) => Math.round(Math.min(15000, 500 * 2 ** attempt) * (0.7 + Math.random() * 0.6));
const b64url = (obj) => btoa(JSON.stringify(obj)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');

export function subscribe({ realtime, channel, token, onEvent, onState }) {
  let ws;
  let closed = false;
  let attempt = 0;
  let timer;
  let watchdog;
  let connectionTimeoutMs = DEFAULT_CONNECTION_TIMEOUT_MS;
  const auth = token ? { host: realtime.http_domain, Authorization: token } : { host: realtime.http_domain, 'x-api-key': realtime.api_key };

  // A half-open socket (tablet Wi-Fi dropped without a close frame) stays "open" forever; any frame, ka included, proves
  // the link is alive, so silence for the whole timeout forces a close and the normal reconnect path.
  function armWatchdog(socket, ms = connectionTimeoutMs) {
    clearTimeout(watchdog);
    watchdog = setTimeout(() => socket.close(), ms);
  }

  function connect() {
    onState?.('connecting');
    ws = new WebSocket(`wss://${realtime.realtime_domain}/event/realtime`, ['aws-appsync-event-ws', `header-${b64url(auth)}`]);
    ws.onopen = () => ws.send(JSON.stringify({ type: 'connection_init' }));
    const socket = ws;
    // Until the ack states the real window, give the handshake a short one so a stalled connect retries promptly.
    armWatchdog(socket, HANDSHAKE_TIMEOUT_MS);
    ws.onmessage = (m) => {
      armWatchdog(socket);
      let msg;
      try {
        msg = JSON.parse(m.data);
      } catch {
        return;
      }
      if (msg.type === 'connection_ack') {
        const ms = Number(msg.connectionTimeoutMs);
        connectionTimeoutMs = ms > 0 ? ms : DEFAULT_CONNECTION_TIMEOUT_MS;
        armWatchdog(socket);
        ws.send(JSON.stringify({ type: 'subscribe', id: randomId(), channel, authorization: auth }));
      } else if (msg.type === 'subscribe_success') {
        // A fresh subscription may have missed events while down; the caller catches up from its last timestamp.
        onState?.(attempt > 0 ? 'resync' : 'live');
        attempt = 0;
      } else if (msg.type === 'data') {
        try {
          onEvent(JSON.parse(msg.event));
        } catch {
          // Ignore malformed event payloads.
        }
      } else if (msg.type === 'subscribe_error' || msg.type === 'error') {
        // A denied or revoked token will be denied again; stop before onclose schedules another connect.
        closed = true;
        clearTimeout(watchdog);
        onState?.('denied');
        socket.close();
      }
    };
    ws.onclose = () => {
      clearTimeout(watchdog);
      if (closed) return;
      onState?.('offline');
      attempt++;
      timer = setTimeout(connect, reconnectDelay(attempt));
    };
  }

  connect();
  return () => {
    closed = true;
    clearTimeout(timer);
    clearTimeout(watchdog);
    ws?.close();
  };
}
