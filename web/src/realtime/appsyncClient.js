import { randomId } from '../state/api.js';
// AppSync Events WebSocket client: one socket, one subscription, reconnect with backoff. Auth is either the public
// API key (spectators) or a role token checked by the appsync-auth Lambda (NSO and Head NSO consoles).
const b64url = (obj) => btoa(JSON.stringify(obj)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');

export function subscribe({ realtime, channel, token, onEvent, onState }) {
  let ws;
  let closed = false;
  let attempt = 0;
  let timer;
  const auth = token ? { host: realtime.http_domain, Authorization: token } : { host: realtime.http_domain, 'x-api-key': realtime.api_key };

  function connect() {
    onState?.('connecting');
    ws = new WebSocket(`wss://${realtime.realtime_domain}/event/realtime`, ['aws-appsync-event-ws', `header-${b64url(auth)}`]);
    ws.onopen = () => ws.send(JSON.stringify({ type: 'connection_init' }));
    ws.onmessage = (m) => {
      let msg;
      try {
        msg = JSON.parse(m.data);
      } catch {
        return;
      }
      if (msg.type === 'connection_ack') {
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
        onState?.('denied');
      }
    };
    ws.onclose = () => {
      if (closed) return;
      onState?.('offline');
      attempt++;
      timer = setTimeout(connect, Math.min(15000, 500 * 2 ** attempt));
    };
  }

  connect();
  return () => {
    closed = true;
    clearTimeout(timer);
    ws?.close();
  };
}
