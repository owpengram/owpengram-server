import { useEffect } from "react";

// The browser tab -- title and favicon -- shows the server's own identity, on
// the sign-in page as well as inside the console, so an operator with several
// servers open can tell the tabs apart.

// Fired after the identity (name or icon) was changed in Server settings, so
// whatever shows it reads it again instead of waiting for a reload.
export const IDENTITY_CHANGED_EVENT = "owpengram:identity-changed";

const IDENTITY_ACTIONS = /\/api\/actions\/(set-server-identity|upload-server-icon|remove-server-icon)$/;

export function announceIdentityChange(url: string) {
  if (IDENTITY_ACTIONS.test(url) && typeof window !== "undefined") {
    window.dispatchEvent(new Event(IDENTITY_CHANGED_EVENT));
  }
}

// Calls `reload` whenever the identity changes (see above).
export function useIdentityChanged(reload: () => void) {
  useEffect(() => {
    window.addEventListener(IDENTITY_CHANGED_EVENT, reload);
    return () => window.removeEventListener(IDENTITY_CHANGED_EVENT, reload);
  }, [reload]);
}

export function tabTitle(serverName: string): string {
  return `${serverName} · Admin`;
}

export function useBrowserTab(serverName: string, iconSrc: string) {
  useEffect(() => {
    document.title = tabTitle(serverName);
  }, [serverName]);

  useEffect(() => {
    let link = document.querySelector<HTMLLinkElement>("link[rel='icon']");
    if (!link) {
      link = document.createElement("link");
      link.rel = "icon";
      document.head.appendChild(link);
    }
    const linkEl = link;
    // Browsers draw the favicon file as-is -- they don't apply the UI's
    // border-radius -- so a square icon would show up square in the tab strip.
    // The round mask is baked into the pixels instead, the way an app icon
    // export would, so the tab matches the round mark everywhere else.
    let cancelled = false;
    const img = new Image();
    img.onload = () => {
      if (cancelled) return;
      const size = 64;
      const canvas = document.createElement("canvas");
      canvas.width = size;
      canvas.height = size;
      const ctx = canvas.getContext("2d");
      if (!ctx) {
        linkEl.type = "";
        linkEl.href = iconSrc;
        return;
      }
      ctx.beginPath();
      ctx.arc(size / 2, size / 2, size / 2, 0, Math.PI * 2);
      ctx.closePath();
      ctx.clip();
      ctx.drawImage(img, 0, 0, size, size);
      linkEl.type = "image/png";
      linkEl.href = canvas.toDataURL("image/png");
    };
    img.onerror = () => {
      // A load failure: the raw URL beats leaving the tab with no icon.
      if (!cancelled) {
        linkEl.type = "";
        linkEl.href = iconSrc;
      }
    };
    img.src = iconSrc;
    return () => {
      cancelled = true;
    };
  }, [iconSrc]);
}
