// An illustration for the sign-in card's header, offered as the alternative
// to the animal in its scene (LoginMascot + LoginScenes): ?art=1 on the
// sign-in URL shows it, no parameter keeps the animal.
//
// The brand mark as your server's beacon, rings going out and a few clients
// on them -- drawn in the public site's vocabulary: the brand blue on dark,
// thin lines, one soft light (the faint grid comes from .login-hero--art).
// Inline SVG, sharp at any DPI, no request. The only motion is a ring that
// slowly fades out, stopped for prefers-reduced-motion (09-site.css).

export type LoginArtVariant = 1;

// null: no (or an unknown) ?art= -- show the animal.
export function loginArtVariant(search: string): LoginArtVariant | null {
  return new URLSearchParams(search).get("art") === "1" ? 1 : null;
}

const W = 480;
const H = 176;

// The brand mark: a rounded hexagon in the button gradient with the ">"
// chevron, centred on (cx, cy); r is the distance from the centre to a corner.
function BrandMark({ cx, cy, r, id }: { cx: number; cy: number; r: number; id: string }) {
  const s = (Math.sqrt(3) / 2) * r;
  const corners = [
    [cx, cy - r],
    [cx + s, cy - r / 2],
    [cx + s, cy + r / 2],
    [cx, cy + r],
    [cx - s, cy + r / 2],
    [cx - s, cy - r / 2]
  ];
  const points = corners.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
  const c = r * 0.36;
  return (
    <g>
      <defs>
        <linearGradient id={`${id}-fill`} x1="0" y1={cy - r} x2="0" y2={cy + r} gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#5a9dff" />
          <stop offset="1" stopColor="#2f74f0" />
        </linearGradient>
      </defs>
      <polygon
        points={points}
        fill={`url(#${id}-fill)`}
        stroke={`url(#${id}-fill)`}
        strokeWidth={r * 0.22}
        strokeLinejoin="round"
      />
      {/* A thin light edge just inside, like the site's buttons. */}
      <polygon
        points={points}
        fill="none"
        stroke="rgba(255,255,255,0.28)"
        strokeWidth="1"
        strokeLinejoin="round"
        transform={`translate(${cx} ${cy}) scale(0.9) translate(${-cx} ${-cy})`}
      />
      <path
        d={`M${cx - c * 0.7} ${cy - c} L${cx + c * 0.8} ${cy} L${cx - c * 0.7} ${cy + c}`}
        fill="none"
        stroke="#f5f7fa"
        strokeWidth={r * 0.2}
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </g>
  );
}

function Glow({ cx, cy, r, id }: { cx: number; cy: number; r: number; id: string }) {
  return (
    <g>
      <defs>
        <radialGradient id={id} cx={cx} cy={cy} r={r} gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#4f94ff" stopOpacity="0.4" />
          <stop offset="0.45" stopColor="#2f74f0" stopOpacity="0.12" />
          <stop offset="1" stopColor="#2f74f0" stopOpacity="0" />
        </radialGradient>
      </defs>
      <circle cx={cx} cy={cy} r={r} fill={`url(#${id})`} />
    </g>
  );
}

// The mark in the middle, rings around it like a signal going
// out from your own server, a few clients sitting on the rings.
function Beacon() {
  const cx = W / 2;
  const cy = 90;
  return (
    <>
      <Glow cx={cx} cy={cy} r={150} id="la1-glow" />
      <g fill="none" stroke="#7db4ff">
        <circle cx={cx} cy={cy} r={62} strokeOpacity="0.34" />
        <circle cx={cx} cy={cy} r={90} strokeOpacity="0.2" strokeDasharray="2 6" strokeLinecap="round" />
        <circle cx={cx} cy={cy} r={122} strokeOpacity="0.12" />
        <circle cx={cx} cy={cy} r={158} strokeOpacity="0.07" />
        <circle className="login-art-pulse" cx={cx} cy={cy} r={62} strokeOpacity="0.5" />
      </g>
      {/* Clients on the rings; the green one is online. */}
      <g fill="#7db4ff">
        <circle cx={cx - 86} cy={cy - 27} r="3.5" />
        <circle cx={cx + 110} cy={cy + 52} r="3" fillOpacity="0.7" />
        <circle cx={cx - 116} cy={cy + 38} r="2.5" fillOpacity="0.55" />
        <circle cx={cx - 34} cy={cy + 83} r="2.5" fillOpacity="0.55" />
        <circle cx={cx + 150} cy={cy - 48} r="2" fillOpacity="0.4" />
        <circle cx={cx - 170} cy={cy - 40} r="2" fillOpacity="0.35" />
      </g>
      <circle cx={cx + 60} cy={cy - 42} r="7" fill="#3ecf8e" fillOpacity="0.16" />
      <circle cx={cx + 60} cy={cy - 42} r="3" fill="#3ecf8e" />
      <BrandMark cx={cx} cy={cy} r={40} id="la1-mark" />
    </>
  );
}

export function LoginArt({ variant }: { variant: LoginArtVariant }) {
  return (
    <svg
      className={`login-art login-art--${variant}`}
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="xMidYMid slice"
      aria-hidden="true"
      focusable="false"
    >
      <Beacon />
    </svg>
  );
}
