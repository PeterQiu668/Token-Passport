import { createHash, pbkdf2Sync, randomBytes, timingSafeEqual } from "node:crypto";

export const WEB_ROLES = new Set(["owner", "admin", "member", "platform_ops"]);
const HASH_ALGORITHM = "sha256";
const DEFAULT_ITERATIONS = 210_000;

export function hashPassword(password, salt = randomBytes(16), iterations = DEFAULT_ITERATIONS) {
  if (typeof password !== "string" || password.length < 12) throw new Error("password must be at least 12 characters");
  const derived = pbkdf2Sync(password, salt, iterations, 32, HASH_ALGORITHM);
  return `pbkdf2_sha256$${iterations}$${salt.toString("base64url")}$${derived.toString("base64url")}`;
}

export function verifyPassword(password, encoded) {
  const [scheme, rawIterations, rawSalt, rawDigest, extra] = String(encoded || "").split("$");
  const iterations = Number(rawIterations);
  if (scheme !== "pbkdf2_sha256" || extra !== undefined || !Number.isSafeInteger(iterations) || iterations < 100_000 || iterations > 1_000_000) return false;
  try {
    const salt = Buffer.from(rawSalt, "base64url");
    const expected = Buffer.from(rawDigest, "base64url");
    if (salt.length < 16 || expected.length !== 32) return false;
    const actual = pbkdf2Sync(String(password || ""), salt, iterations, expected.length, HASH_ALGORITHM);
    return timingSafeEqual(actual, expected);
  } catch {
    return false;
  }
}

export function parseAuthUsers(encoded) {
  if (!encoded) return [];
  let value;
  try {
    value = JSON.parse(Buffer.from(encoded, "base64").toString("utf8"));
  } catch {
    throw new Error("PASSPORT_WEB_AUTH_USERS_B64 must be base64 JSON");
  }
  if (!Array.isArray(value) || value.length > 100) throw new Error("auth users must be an array with at most 100 entries");
  const emails = new Set();
  return value.map((entry) => {
    const email = String(entry?.email || "").trim().toLowerCase();
    const role = String(entry?.role || "");
    const tenantID = String(entry?.tenant_id || "").trim();
    const userID = String(entry?.user_id || "").trim();
    const hashParts = String(entry?.password_hash || "").split("$");
    const iterations = Number(hashParts[1]);
    const hashValid = hashParts.length === 4 && hashParts[0] === "pbkdf2_sha256" &&
      Number.isSafeInteger(iterations) && iterations >= 100_000 && iterations <= 1_000_000 &&
      Buffer.from(hashParts[2] || "", "base64url").length >= 16 &&
      Buffer.from(hashParts[3] || "", "base64url").length === 32;
    if (!email.includes("@") || emails.has(email) || !WEB_ROLES.has(role) || !tenantID || !userID || !hashValid) {
      throw new Error("auth user has invalid or duplicate identity fields");
    }
    emails.add(email);
    return Object.freeze({
      email,
      display_name: String(entry?.display_name || email).trim().slice(0, 80),
      password_hash: String(entry.password_hash),
      tenant_id: tenantID,
      user_id: userID,
      role,
    });
  });
}

function digest(token) {
  return createHash("sha256").update(token).digest("base64url");
}

export class WebSessionStore {
  constructor({ ttlMs = 8 * 60 * 60 * 1000, now = () => Date.now() } = {}) {
    this.ttlMs = ttlMs;
    this.now = now;
    this.sessions = new Map();
  }

  create(identity, controlToken) {
    const token = randomBytes(32).toString("base64url");
    const session = {
      identity: Object.freeze({ ...identity }),
      controlToken,
      csrfToken: randomBytes(32).toString("base64url"),
      expiresAt: this.now() + this.ttlMs,
    };
    this.sessions.set(digest(token), session);
    return { token, session };
  }

  read(token) {
    if (!token) return null;
    const key = digest(token);
    const session = this.sessions.get(key);
    if (!session) return null;
    if (session.expiresAt <= this.now()) {
      this.sessions.delete(key);
      return null;
    }
    return session;
  }

  delete(token) {
    if (token) this.sessions.delete(digest(token));
  }
}

export class ControlWebSessionStore {
  constructor({ controlURL, internalToken, ttlSeconds = 28_800, fetchImpl = fetch } = {}) {
    if (!controlURL || !internalToken) throw new Error("control-backed sessions require Control URL and internal token");
    this.controlURL = String(controlURL).replace(/\/$/, "");
    this.internalToken = internalToken;
    this.ttlSeconds = ttlSeconds;
    this.fetchImpl = fetchImpl;
  }

  async request(path, input, { missingIsNull = false } = {}) {
    const response = await this.fetchImpl(`${this.controlURL}${path}`, {
      method: "POST",
      headers: { "content-type": "application/json", "x-internal-service-token": this.internalToken },
      body: JSON.stringify(input),
      signal: AbortSignal.timeout(10_000),
    });
    const text = await response.text();
    let value = {};
    try { value = text ? JSON.parse(text) : {}; } catch { value = {}; }
    if (!response.ok) {
      if (missingIsNull && [401, 404].includes(response.status)) return null;
      const error = new Error(value?.error?.message || `session service returned ${response.status}`);
      error.status = response.status;
      throw error;
    }
    return value;
  }

  async create(identity, controlToken) {
    const csrfToken = randomBytes(32).toString("base64url");
    const value = await this.request("/internal/v1/web-sessions", {
      tenant_id: identity.tenant_id,
      user_id: identity.user_id,
      control_token: controlToken,
      csrf_token: csrfToken,
      ttl_seconds: this.ttlSeconds,
    });
    const expiresAt = Date.parse(value.expires_at);
    if (!value.session_token || !Number.isFinite(expiresAt)) throw new Error("session service returned an invalid session");
    return {
      token: value.session_token,
      session: {
        identity: Object.freeze({ ...identity, ...value.identity }),
        controlToken,
        csrfToken,
        expiresAt,
      },
    };
  }

  async read(token, csrfToken) {
    if (!token || !csrfToken) return null;
    const value = await this.request("/internal/v1/web-sessions/resolve", {
      session_token: token,
      csrf_token: csrfToken,
    }, { missingIsNull: true });
    if (!value) return null;
    const expiresAt = Date.parse(value.expires_at);
    if (!value.control_token || !Number.isFinite(expiresAt)) return null;
    return {
      identity: Object.freeze({ ...value.identity }),
      controlToken: value.control_token,
      csrfToken,
      expiresAt,
    };
  }

  async delete(token) {
    if (!token) return;
    await this.request("/internal/v1/web-sessions/revoke", { session_token: token }, { missingIsNull: true });
  }
}

export function parseCookies(header) {
  const result = new Map();
  for (const part of String(header || "").split(";")) {
    const separator = part.indexOf("=");
    if (separator <= 0) continue;
    result.set(part.slice(0, separator).trim(), decodeURIComponent(part.slice(separator + 1).trim()));
  }
  return result;
}

export function sessionCookie(value, { secure = false, maxAge = 28_800 } = {}) {
  const parts = [`tp_session=${encodeURIComponent(value)}`, "Path=/", "HttpOnly", "SameSite=Lax", `Max-Age=${Math.max(0, Math.floor(maxAge))}`];
  if (secure) parts.push("Secure");
  return parts.join("; ");
}

export function csrfCookie(value, { secure = false, maxAge = 28_800 } = {}) {
  const parts = [`tp_csrf=${encodeURIComponent(value)}`, "Path=/", "SameSite=Strict", `Max-Age=${Math.max(0, Math.floor(maxAge))}`];
  if (secure) parts.push("Secure");
  return parts.join("; ");
}

export function requiresCSRF(method) {
  return !["GET", "HEAD", "OPTIONS"].includes(String(method || "GET").toUpperCase());
}
