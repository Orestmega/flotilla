// HTTP helpers for the flotilla API.
import { t } from "./i18n.js";
import { translateServerText } from "./i18n-events.js";

export class ApiError extends Error {
  constructor(message, status, reason, body) {
    super(message);
    this.status = status;
    this.reason = reason;
    this.body = body;
  }
}

/**
 * api("GET", "/api/v1/pods")
 * api("POST", "/api/v1/apply", yamlText, { contentType: "application/yaml" })
 */
export async function api(method, path, body, opts = {}) {
  const headers = { "X-Flotilla-Request": "1" };
  let payload;
  if (body !== undefined) {
    if (typeof body === "string") {
      payload = body;
      headers["Content-Type"] = opts.contentType || "text/plain";
    } else {
      payload = JSON.stringify(body);
      headers["Content-Type"] = "application/json";
    }
  }
  let res;
  try {
    res = await fetch(path, { method, headers, body: payload, credentials: "same-origin" });
  } catch {
    // The browser could not reach the server at all (flotilla was stopped).
    throw new ApiError(t("common.serverUnreachable"), 0, "Unreachable", null);
  }
  const type = res.headers.get("Content-Type") || "";
  const data = type.includes("json") ? await res.json().catch(() => null) : await res.text();
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith("/api/auth/")) {
      window.dispatchEvent(new CustomEvent("flotilla:unauthorized"));
    }
    // The message is shown to people; the server's own words stay in body.message.
    const raw = data?.message || (typeof data === "string" && data.trim());
    const msg = raw ? translateServerText(raw) : t("common.serverError", { code: res.status });
    throw new ApiError(msg, res.status, data && data.reason, data);
  }
  return data;
}

export const get = (path) => api("GET", path);
export const post = (path, body, opts) => api("POST", path, body, opts);
export const put = (path, body) => api("PUT", path, body);
export const del = (path) => api("DELETE", path);

export const enc = encodeURIComponent;
