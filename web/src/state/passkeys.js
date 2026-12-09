import 'webauthn-polyfills';
import { post } from './api.js';

const ZERO_AAGUID = '00000000-0000-0000-0000-000000000000';

// Common passkey provider AAGUIDs for UX hints only (never used for security decisions).
const AAGUID_PROVIDERS = {
  'ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4': 'Google Password Manager',
  'adce0002-35bc-c60a-648b-0b25f1f05503': 'Chrome on Mac',
  'fbfc3007-154e-4ecc-8c0b-6e020557d7bd': 'iCloud Keychain',
  'dd4ec289-e01d-41c9-bb89-70fa845d4bf2': 'iCloud Keychain',
  '08987058-cadc-4b81-b6e1-30de50dcbe96': 'Windows Hello',
  '9ddd1817-af5a-4672-a2b9-3e3dd95000a9': 'Windows Hello',
  '6028b017-b1d4-4c02-b4b3-afcdafc96bb2': 'Windows Hello',
  'bada5566-a7aa-401f-bd96-45619a55120d': '1Password',
  'd548826e-79b4-db40-a3d8-11116f7e8349': 'Bitwarden',
  '531126d6-e717-415c-9320-3d9aa6981239': 'Dashlane',
  '2fc0579f-8113-47ea-b116-bb5a8db9202a': 'YubiKey 5 Series',
  'ee882879-721c-4913-9775-3dfcce97072a': 'YubiKey 5 Series',
};

export function aaguidProviderName(aaguid) {
  if (!aaguid || aaguid === ZERO_AAGUID) return '';
  return AAGUID_PROVIDERS[aaguid.toLowerCase()] || '';
}

// Valid unpadded Base64URL: non-empty, [A-Za-z0-9_-] only, no '=' padding, length % 4 !== 1.
export function isValidBase64Url(value) {
  return typeof value === 'string' && value.length > 0 && value.length % 4 !== 1 && /^[A-Za-z0-9_-]+$/.test(value);
}

export async function getPasskeyCapabilities() {
  if (typeof window === 'undefined' || !window.isSecureContext || !window.PublicKeyCredential || !navigator.credentials) {
    return { supported: false, platformAuthenticator: false, conditionalGet: false };
  }
  try {
    if (typeof PublicKeyCredential.getClientCapabilities === 'function') {
      const caps = await PublicKeyCredential.getClientCapabilities();
      return {
        supported: true,
        platformAuthenticator: Boolean(caps.passkeyPlatformAuthenticator),
        conditionalGet: Boolean(caps.conditionalGet),
      };
    }
    return { supported: true, platformAuthenticator: true, conditionalGet: false };
  } catch {
    return { supported: false, platformAuthenticator: false, conditionalGet: false };
  }
}

export async function signalUnknownCredential(rpId, credentialId) {
  if (typeof window === 'undefined' || !window.PublicKeyCredential?.signalUnknownCredential) return;
  if (!rpId || !isValidBase64Url(credentialId)) return;
  try {
    await PublicKeyCredential.signalUnknownCredential({ rpId, credentialId });
  } catch (err) {
    console.warn('signalUnknownCredential sync warning:', err);
  }
}

export async function signalAllAcceptedCredentials(rpId, userId, credentials) {
  if (typeof window === 'undefined' || !window.PublicKeyCredential?.signalAllAcceptedCredentials) return;
  const ids = (credentials ?? []).map((c) => c.id);
  if (!rpId || !isValidBase64Url(userId) || !ids.every(isValidBase64Url)) return;
  try {
    await PublicKeyCredential.signalAllAcceptedCredentials({
      rpId,
      userId,
      allAcceptedCredentialIds: ids,
    });
  } catch (err) {
    console.warn('signalAllAcceptedCredentials sync warning:', err);
  }
}

export async function signalCurrentUserDetails(rpId, userId, name, displayName = name) {
  if (typeof window === 'undefined' || !window.PublicKeyCredential?.signalCurrentUserDetails) return;
  if (!rpId || !isValidBase64Url(userId) || !name) return;
  try {
    await PublicKeyCredential.signalCurrentUserDetails({
      rpId,
      userId,
      name,
      displayName,
    });
  } catch (err) {
    console.warn('signalCurrentUserDetails sync warning:', err);
  }
}

export async function registerPasskey(name = '') {
  const optionsJSON = await post('/api/auth/passkeys/register/options');
  const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(optionsJSON);

  let credential;
  try {
    credential = await navigator.credentials.create({ publicKey });
  } catch (err) {
    if (err?.name === 'InvalidStateError') {
      throw new Error('A passkey for this account already exists on this authenticator.');
    }
    if (err?.name === 'SecurityError') {
      throw new Error('Passkeys require a secure HTTPS origin matching this site.');
    }
    if (err?.name === 'NotAllowedError' || err?.name === 'AbortError') {
      return null;
    }
    throw err;
  }
  if (!credential) return null;

  const encoded = credential.toJSON();
  try {
    return await post('/api/auth/passkeys/register/verify', { name: name.trim(), credential: encoded });
  } catch (err) {
    if (err?.status >= 400 && err?.status < 500) {
      await signalUnknownCredential(publicKey.rp?.id, encoded.id);
    }
    throw err;
  }
}

export async function authenticateWithPasskey({ mediation, signal } = {}) {
  let optionsJSON;
  try {
    optionsJSON = await post('/api/auth/passkeys/login/options', {}, { signal });
  } catch (err) {
    if (err?.name === 'AbortError' || signal?.aborted) return null;
    throw err;
  }
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(optionsJSON);

  let credential;
  try {
    credential = await navigator.credentials.get({
      publicKey,
      ...(signal ? { signal } : {}),
      ...(mediation ? { mediation } : {}),
    });
  } catch (err) {
    if (err?.name === 'NotAllowedError' || err?.name === 'AbortError') {
      return null;
    }
    throw err;
  }
  if (!credential) return null;

  const encoded = credential.toJSON();
  try {
    return await post('/api/auth/passkeys/login/verify', encoded);
  } catch (err) {
    if (err?.status === 404) {
      await signalUnknownCredential(publicKey.rpId, encoded.id);
    }
    throw err;
  }
}
