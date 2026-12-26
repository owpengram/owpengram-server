import { useEffect, useRef, useState, type CSSProperties } from "react";
import { withBase } from "../lib/base";

// The animal on the sign-in card: one of the heads from our own Animals
// sticker pack (owpengram-stickerpacks, made from Microsoft Fluent Emoji, MIT
// -- public/mascots/LICENSE-fluent-emoji.txt), a different one on every visit.
//
// The clips are short looping videos (VP9 with alpha, ~30 KB each, bundled in
// the panel, no network fetch), so there are no separate eye or head layers to
// steer the way the old monkey's Lottie frames were. The reactions are done on
// the whole head instead, which reads the same at this size:
//   - an empty field: the clip just plays, the animal looks at you;
//   - typing the username: it turns and tips its head toward the caret and
//     follows it along the field (lookX, -1 = left end, 1 = right end);
//   - the password step: it ducks down behind the ledge of the card so it
//     cannot see what is typed, and comes back up on "Back".
const ANIMALS = [
  "bear",
  "cow-face",
  "fox",
  "frog",
  "hamster",
  "koala",
  "lion",
  "owl",
  "panda",
  "pig-face",
  "rabbit-face",
  "raccoon"
] as const;

const LAST_KEY = "owpengram.login.mascot";

// A different animal from the one shown last time in this browser, so a
// reload always brings someone new.
function pickAnimal(): string {
  let last = "";
  try {
    last = localStorage.getItem(LAST_KEY) ?? "";
  } catch {
    // Private mode or blocked storage: any animal will do.
  }
  const pool = ANIMALS.filter((name) => name !== last);
  const animal = pool[Math.floor(Math.random() * pool.length)] ?? ANIMALS[0];
  try {
    localStorage.setItem(LAST_KEY, animal);
  } catch {
    // Not remembering it only means it may repeat.
  }
  return animal;
}

// Browsers without VP9-with-alpha in WebM get the still first frame instead
// of a clip on a black box. Safari plays VP9 WebM but drops its alpha
// channel, so it is sent to the still as well.
function canPlayAlphaWebm(): boolean {
  if (typeof document === "undefined" || typeof navigator === "undefined") return false;
  if (/Apple/.test(navigator.vendor ?? "")) return false;
  const probe = document.createElement("video");
  return probe.canPlayType('video/webm; codecs="vp9"') !== "";
}

export function LoginMascot({ hiding, lookX }: { hiding: boolean; lookX: number | null }) {
  const [animal] = useState(pickAnimal);
  const [video, setVideo] = useState(canPlayAlphaWebm);
  const videoRef = useRef<HTMLVideoElement>(null);

  // React does not reflect `muted` onto the element reliably, and a video that
  // is not muted is not allowed to autoplay.
  useEffect(() => {
    const node = videoRef.current;
    if (!node) return;
    node.muted = true;
    void node.play().catch(() => undefined);
  }, [video]);

  const state = hiding ? "hiding" : lookX === null ? "idle" : "watching";
  const style = { "--look": String(lookX ?? 0) } as CSSProperties;
  const still = withBase(`/mascots/${animal}.webp`);

  return (
    <div className={`login-mascot is-${state}`} style={style} aria-hidden="true" data-animal={animal}>
      <div className="login-mascot-head">
        {video ? (
          <video
            ref={videoRef}
            src={withBase(`/mascots/${animal}.webm`)}
            poster={still}
            muted
            loop
            autoPlay
            playsInline
            preload="auto"
            disablePictureInPicture
            onError={() => setVideo(false)}
          />
        ) : (
          <img src={still} alt="" draggable={false} />
        )}
      </div>
    </div>
  );
}

// Where the caret is along the username field, from -1 (left end) to 1 (right
// end), measured from the typed text's real width in the field's own font --
// the animal looks at the caret, not at a character count. null when there is
// nothing typed.
let measureContext: CanvasRenderingContext2D | null = null;

export function caretLook(input: HTMLInputElement | null, text: string): number | null {
  if (!input || !text) return null;
  const rect = input.getBoundingClientRect();
  if (rect.width <= 0) return null;
  const style = getComputedStyle(input);
  if (!measureContext) {
    measureContext = document.createElement("canvas").getContext("2d");
  }
  let width = text.length * 8;
  if (measureContext) {
    measureContext.font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
    width = measureContext.measureText(text).width;
  }
  const padLeft = parseFloat(style.paddingLeft) || 0;
  const padRight = parseFloat(style.paddingRight) || 0;
  const inner = Math.max(0, rect.width - padLeft - padRight);
  const caret = padLeft + Math.min(width, inner);
  return Math.max(-1, Math.min(1, (caret - rect.width / 2) / (rect.width / 2)));
}
