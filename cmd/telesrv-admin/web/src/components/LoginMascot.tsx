import { useEffect, useRef, useState, type CSSProperties } from "react";
import { withBase } from "../lib/base";
import { eyeLine } from "../lib/loginAnimals";

// The animal on the sign-in card: one of the heads from our own Animals
// sticker pack (owpengram-stickerpacks, made from Microsoft Fluent Emoji, MIT
// -- public/mascots/LICENSE-fluent-emoji.txt), a different one on every visit.
//
// The clip is a short looping video (VP9 with alpha, ~30 KB each, bundled in
// the panel, no network fetch) and it simply plays -- the owner did not want
// the head turned toward the typed text. The one reaction is on the password
// step: the animal sinks behind the ledge of the card until its eyes are just
// below it, so it cannot see what is typed, and comes back up on "Back".

// Browsers without VP9-with-alpha in WebM get the still first frame instead
// of a clip on a black box. Safari plays VP9 WebM but drops its alpha
// channel, so it is sent to the still as well.
function canPlayAlphaWebm(): boolean {
  if (typeof document === "undefined" || typeof navigator === "undefined") return false;
  if (/Apple/.test(navigator.vendor ?? "")) return false;
  const probe = document.createElement("video");
  return probe.canPlayType('video/webm; codecs="vp9"') !== "";
}

// The animal is picked by the sign-in page (lib/loginAnimals.ts), which also
// draws its scene behind it (LoginScenes.tsx).
export function LoginMascot({ animal, hiding }: { animal: string; hiding: boolean }) {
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

  const still = withBase(`/mascots/${animal}.webp`);

  return (
    <div
      className={`login-mascot${hiding ? " is-hiding" : ""}`}
      style={{ "--eye-line": String(eyeLine(animal)) } as CSSProperties}
      aria-hidden="true"
      data-animal={animal}
    >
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
