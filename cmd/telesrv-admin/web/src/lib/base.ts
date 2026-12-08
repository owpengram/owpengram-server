// The panel can be served under a URL path prefix behind a reverse proxy
// (TELESRV_ADMIN_UI_BASE_PATH=/admin). telesrv-admin names the prefix in the
// served page's <base href>. Routes, API calls and asset URLs in the code are
// written from the root: withBase adds the prefix on the way out, stripBase
// removes it from the address bar so routing keeps seeing root paths.
function readBase(): string {
  const href = document.querySelector("base")?.getAttribute("href");
  if (!href) return "";
  try {
    return new URL(href, window.location.origin).pathname.replace(/\/+$/, "");
  } catch {
    return "";
  }
}

export const BASE = readBase();

export function withBase(path: string): string {
  if (!BASE || !path.startsWith("/") || path.startsWith("//")) return path;
  return `${BASE}${path}`;
}

export function stripBase(pathname: string): string {
  if (!BASE) return pathname;
  if (pathname === BASE) return "/";
  if (pathname.startsWith(`${BASE}/`)) return pathname.slice(BASE.length);
  return pathname;
}
