import type { ReactNode } from "react";

// The backdrop behind each animal on the sign-in card: a small night scene of
// its own (panda in bamboo, koala on a eucalyptus branch, frog in a swamp...).
//
// Drawn in the site's language rather than as a picture book: everything is
// the brand blue at different strengths on the dark card -- far things faint,
// near things darker with a thin rim of light -- so the colourful 3D animal in
// front stays the only loud thing. Inline SVG: sharp at any DPI, no requests,
// a few KB for all twelve. Motion is slow and small (a sway, a twinkle, a
// turning windmill) and stops for prefers-reduced-motion (09-site.css).

export const SCENE_W = 480;
export const SCENE_H = 168;
const GROUND = 160;

// Blue at the strengths the scenes are built from.
const FAR = "rgba(79,148,255,0.10)";
const MID = "rgba(79,148,255,0.17)";
const NEAR = "#152645";
const DEEP = "#0f1b31";
const RIM = "rgba(125,180,255,0.42)";
const PALE = "#a3c8ff";
const LIGHT = "#cfe2ff";

// A small deterministic random, so a scene is drawn the same every time.
function seeded(seed: number) {
  let t = seed >>> 0;
  return () => {
    t += 0x6d2b79f5;
    let r = Math.imul(t ^ (t >>> 15), 1 | t);
    r ^= r + Math.imul(r ^ (r >>> 7), 61 | r);
    return ((r ^ (r >>> 14)) >>> 0) / 4294967296;
  };
}

function Sky({ id, cx = 240, cy = 96, strength = 0.32 }: { id: string; cx?: number; cy?: number; strength?: number }) {
  return (
    <>
      <defs>
        <radialGradient id={id} cx={cx} cy={cy} r={200} gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#4f94ff" stopOpacity={strength} />
          <stop offset="0.5" stopColor="#2f74f0" stopOpacity={strength * 0.3} />
          <stop offset="1" stopColor="#2f74f0" stopOpacity="0" />
        </radialGradient>
      </defs>
      <rect width={SCENE_W} height={SCENE_H} fill={`url(#${id})`} />
    </>
  );
}

function Stars({ seed, count = 18, top = 70 }: { seed: number; count?: number; top?: number }) {
  const rnd = seeded(seed);
  const stars: ReactNode[] = [];
  for (let i = 0; i < count; i++) {
    const x = rnd() * SCENE_W;
    const y = 6 + rnd() * top;
    // Keep the middle clear: the animal is there.
    if (x > 160 && x < 320) continue;
    const r = 0.6 + rnd() * 1.1;
    stars.push(
      <circle
        key={i}
        className={i % 4 === 0 ? "scene-twinkle" : undefined}
        style={i % 4 === 0 ? { animationDelay: `${(i * 0.7) % 5}s` } : undefined}
        cx={x.toFixed(1)}
        cy={y.toFixed(1)}
        r={r.toFixed(2)}
        fill={LIGHT}
        fillOpacity={0.35 + rnd() * 0.4}
      />
    );
  }
  return <g>{stars}</g>;
}

function Moon({ id, cx, cy, r, crescent = false }: { id: string; cx: number; cy: number; r: number; crescent?: boolean }) {
  return (
    <g>
      <defs>
        <radialGradient id={id} cx={cx} cy={cy} r={r * 4} gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#7db4ff" stopOpacity="0.35" />
          <stop offset="1" stopColor="#7db4ff" stopOpacity="0" />
        </radialGradient>
        {crescent && (
          <mask id={`${id}-m`}>
            <rect x={cx - r - 2} y={cy - r - 2} width={r * 2 + 4} height={r * 2 + 4} fill="#fff" />
            <circle cx={cx + r * 0.45} cy={cy - r * 0.25} r={r * 0.85} fill="#000" />
          </mask>
        )}
      </defs>
      <circle cx={cx} cy={cy} r={r * 4} fill={`url(#${id})`} />
      <circle cx={cx} cy={cy} r={r} fill={LIGHT} fillOpacity="0.9" mask={crescent ? `url(#${id}-m)` : undefined} />
    </g>
  );
}

function hill(y: number, wobble: number, seed: number): string {
  const rnd = seeded(seed);
  let d = `M0 ${y}`;
  for (let x = 0; x < SCENE_W; x += 80) {
    const cy = y - wobble + rnd() * wobble * 2;
    d += ` Q${x + 40} ${cy.toFixed(1)} ${x + 80} ${y}`;
  }
  return `${d} V${SCENE_H} H0 Z`;
}

function Grass({ seed, from, to, y, height = 12, color = NEAR }: { seed: number; from: number; to: number; y: number; height?: number; color?: string }) {
  const rnd = seeded(seed);
  let d = "";
  for (let x = from; x < to; x += 3 + rnd() * 4) {
    const h = height * (0.5 + rnd() * 0.7);
    const lean = (rnd() - 0.5) * 8;
    d += `M${x.toFixed(1)} ${y} q${(lean / 2).toFixed(1)} ${(-h / 2).toFixed(1)} ${lean.toFixed(1)} ${(-h).toFixed(1)} `;
  }
  return <path d={d} fill="none" stroke={color} strokeWidth="1.6" strokeLinecap="round" />;
}

// --- The twelve scenes -------------------------------------------------------

// Panda: a bamboo grove, stalks thick and dark at the edges, faint far back.
function Bamboo() {
  const stalks = [
    { x: 6, w: 16, near: true }, { x: 44, w: 11, near: false }, { x: 86, w: 14, near: true },
    { x: 128, w: 9, near: false }, { x: 150, w: 7, near: false },
    { x: 322, w: 7, near: false }, { x: 344, w: 10, near: false }, { x: 380, w: 15, near: true },
    { x: 424, w: 11, near: false }, { x: 456, w: 17, near: true }
  ];
  const leaf = "M0 0 Q14 -6 34 0 Q14 5 0 0 Z";
  return (
    <>
      <Sky id="ls-bamboo-sky" />
      <Stars seed={11} count={10} top={40} />
      {stalks.map((s, i) => {
        const fill = s.near ? NEAR : MID;
        const nodes = [];
        for (let y = 18 + (i % 3) * 9; y < GROUND; y += 34) nodes.push(y);
        return (
          <g key={s.x}>
            <rect x={s.x} y={-8} width={s.w} height={GROUND + 16} rx={s.w / 2} fill={fill} />
            {s.near && <rect x={s.x + s.w - 2} y={-8} width={1.4} height={GROUND + 16} fill={RIM} />}
            {nodes.map((y) => (
              <rect key={y} x={s.x - 1} y={y} width={s.w + 2} height={2.4} rx={1.2} fill={s.near ? "#1d3760" : "rgba(125,180,255,0.22)"} />
            ))}
            <g className="scene-sway" style={{ animationDelay: `${i * 0.6}s` }} fill={s.near ? "#1b3359" : "rgba(125,180,255,0.2)"}>
              {nodes.slice(0, 3).map((y, j) => {
                const right = (i + j) % 2 === 0;
                const x = right ? s.x + s.w : s.x;
                return (
                  <g key={y} transform={`translate(${x} ${y}) rotate(${right ? -28 + j * 9 : 208 - j * 9})`}>
                    <path d={leaf} />
                    <path d={leaf} transform="rotate(22) scale(0.8)" />
                  </g>
                );
              })}
            </g>
          </g>
        );
      })}
      <path d={hill(GROUND, 3, 3)} fill={DEEP} />
      <Grass seed={4} from={0} to={480} y={GROUND + 1} height={9} />
    </>
  );
}

// Koala: on a eucalyptus branch across the band, long thin leaves hanging.
function Eucalyptus() {
  const leaf = "M0 0 C4 10 4 22 0 34 C-4 22 -4 10 0 0 Z";
  const leaves = [
    [26, 112, 14], [48, 104, -8], [70, 116, 22], [104, 108, -14], [136, 124, 10],
    [344, 122, -12], [372, 110, 16], [404, 104, -6], [432, 116, 12], [458, 106, -18],
    [92, 60, 8], [118, 52, -12], [380, 50, 10], [404, 62, -10]
  ];
  return (
    <>
      <Sky id="ls-euca-sky" />
      <Moon id="ls-euca-moon" cx={404} cy={34} r={13} />
      <Stars seed={21} count={14} top={60} />
      {/* Far branches in the back. */}
      <path d="M-10 70 C60 60 90 40 140 30 M480 64 C420 56 390 40 350 30" fill="none" stroke={MID} strokeWidth="5" strokeLinecap="round" />
      {leaves.slice(10).map(([x, y, r]) => (
        <path key={`${x}-${y}`} d={leaf} transform={`translate(${x} ${y}) rotate(${r}) scale(0.8)`} fill={MID} />
      ))}
      {/* The branch the koala holds on to. */}
      <path d="M-12 150 C80 134 150 140 240 150 C330 160 400 134 492 126" fill="none" stroke={NEAR} strokeWidth="15" strokeLinecap="round" />
      <path d="M-12 144 C80 128 150 134 240 144 C330 154 400 128 492 120" fill="none" stroke={RIM} strokeWidth="1.2" strokeLinecap="round" />
      <path d="M96 140 C110 124 118 116 132 108 M372 140 C392 124 410 118 430 112" fill="none" stroke={NEAR} strokeWidth="6" strokeLinecap="round" />
      <g className="scene-sway" fill="#1b3359">
        {leaves.slice(0, 10).map(([x, y, r]) => (
          <path key={`${x}-${y}`} d={leaf} transform={`translate(${x} ${y}) rotate(${r})`} />
        ))}
      </g>
    </>
  );
}

// Frog: a swamp at night -- water, lily pads, reeds and cattails, fireflies.
function Swamp() {
  const pad = (cx: number, cy: number, rx: number, fill: string) =>
    `M${cx} ${cy} L${cx + rx * 0.9} ${cy - rx * 0.06} A${rx} ${rx * 0.24} 0 1 1 ${cx + rx * 0.86} ${cy + rx * 0.08} Z`;
  const reeds: Array<[number, number, number]> = [
    [24, 58, -4], [38, 40, 3], [54, 66, -2], [72, 50, 5], [118, 76, -3],
    [362, 70, 3], [404, 48, -4], [420, 62, 2], [444, 38, -3], [462, 56, 4]
  ];
  return (
    <>
      <Sky id="ls-swamp-sky" />
      <Moon id="ls-swamp-moon" cx={86} cy={30} r={12} />
      <Stars seed={31} count={12} top={50} />
      <path d={hill(124, 6, 5)} fill={FAR} />
      {/* Water. */}
      <rect x="0" y="134" width={SCENE_W} height={SCENE_H - 134} fill="#0e1a30" />
      <rect x="0" y="134" width={SCENE_W} height="1.2" fill={RIM} />
      <g className="scene-drift" stroke="rgba(125,180,255,0.25)" strokeWidth="1.2" strokeLinecap="round">
        <path d="M30 146h26M120 152h18M330 148h30M420 156h22M200 162h14" />
      </g>
      <path d="M80 140h12M84 146h6" stroke="rgba(207,226,255,0.4)" strokeWidth="1.2" strokeLinecap="round" />
      {/* Reeds and cattails. */}
      <g fill="none" stroke={NEAR} strokeWidth="2.4" strokeLinecap="round">
        {reeds.map(([x, top, lean]) => (
          <path key={x} d={`M${x} 140 Q${x + lean} ${(140 + top) / 2} ${x + lean * 2} ${top}`} />
        ))}
      </g>
      <g fill="#1d3760">
        {reeds.filter((_, i) => i % 2 === 0).map(([x, top, lean]) => (
          <rect key={x} x={x + lean * 2 - 3} y={top - 2} width="6" height="20" rx="3" />
        ))}
      </g>
      {/* Lily pads; the big one is where the frog sits. */}
      <path d={pad(130, 146, 26, NEAR)} fill="#1a3358" />
      <path d={pad(370, 150, 30, NEAR)} fill="#1a3358" />
      <path d={pad(440, 140, 16, NEAR)} fill={MID} />
      <path d={pad(240, 158, 86, NEAR)} fill="#182f52" />
      <path d={pad(240, 158, 86, NEAR)} fill="none" stroke={RIM} strokeWidth="1" />
      {/* Fireflies. */}
      <g fill="#e6f0ff">
        {[[96, 92], [150, 70], [344, 86], [396, 104], [440, 80], [60, 110]].map(([x, y], i) => (
          <circle key={x} className="scene-twinkle" style={{ animationDelay: `${i * 0.8}s` }} cx={x} cy={y} r="1.6" />
        ))}
      </g>
    </>
  );
}

// Owl: a library -- shelves of books on both sides, an arched window with
// the moon behind the owl.
function Library() {
  const shelf = (x0: number, x1: number, seed: number) => {
    const rnd = seeded(seed);
    const out: ReactNode[] = [];
    [44, 92, 140].forEach((y, row) => {
      out.push(<rect key={`p${row}`} x={x0} y={y} width={x1 - x0} height="4" fill="#1d3760" />);
      let x = x0 + 4;
      while (x < x1 - 10) {
        const w = 6 + rnd() * 8;
        const h = 22 + rnd() * 18;
        const tone = rnd();
        const fill = tone < 0.33 ? "#1a3358" : tone < 0.66 ? "#203f6b" : "rgba(79,148,255,0.28)";
        if (rnd() < 0.08 && x < x1 - 30) {
          out.push(<rect key={`${row}-${x}`} x={x} y={y - h} width={w} height={h} rx="1.5" fill={fill} transform={`rotate(14 ${x + w} ${y})`} />);
          x += w + 8;
          continue;
        }
        out.push(<rect key={`${row}-${x}`} x={x} y={y - h} width={w} height={h} rx="1.5" fill={fill} />);
        if (rnd() < 0.5) out.push(<rect key={`b${row}-${x}`} x={x} y={y - h + 5} width={w} height="1.4" fill="rgba(207,226,255,0.22)" />);
        x += w + 1.5;
      }
    });
    return out;
  };
  return (
    <>
      <Sky id="ls-lib-sky" strength={0.22} />
      {/* The window. */}
      <path d="M186 160 V70 A54 54 0 0 1 294 70 V160 Z" fill="#0f2140" />
      <Moon id="ls-lib-moon" cx={262} cy={58} r={11} />
      <g fill={LIGHT} fillOpacity="0.5">
        <circle cx="210" cy="44" r="1" /><circle cx="226" cy="78" r="0.8" /><circle cx="280" cy="96" r="0.9" />
      </g>
      <path d="M186 160 V70 A54 54 0 0 1 294 70 V160 M240 16 V160 M186 92 H294" fill="none" stroke={NEAR} strokeWidth="5" />
      <path d="M186 160 V70 A54 54 0 0 1 294 70 V160" fill="none" stroke={RIM} strokeWidth="1" />
      {/* Shelves. */}
      <rect x="0" y="0" width="160" height={GROUND} fill="#0d1729" />
      <rect x="320" y="0" width="160" height={GROUND} fill="#0d1729" />
      {shelf(4, 156, 7)}
      {shelf(324, 476, 9)}
      <rect x="156" y="0" width="5" height={GROUND} fill="#1d3760" />
      <rect x="319" y="0" width="5" height={GROUND} fill="#1d3760" />
      {/* A reading lamp's light on the right shelf. */}
      <circle className="scene-twinkle-slow" cx="400" cy="40" r="46" fill="rgba(125,180,255,0.08)" />
      <rect x="0" y={GROUND} width={SCENE_W} height={SCENE_H - GROUND} fill={DEEP} />
      <rect x="0" y={GROUND} width={SCENE_W} height="1" fill={RIM} />
    </>
  );
}

function pine(x: number, base: number, h: number): string {
  const w = h * 0.4;
  let d = `M${x - 1.5} ${base} V${base - h * 0.16} H${x + 1.5} V${base} Z`;
  for (let i = 0; i < 3; i++) {
    const top = base - h + i * h * 0.22;
    const bottom = base - h * 0.14 - (2 - i) * h * 0.2;
    const half = w * (0.5 + i * 0.25);
    d += ` M${x} ${top.toFixed(1)} L${(x + half).toFixed(1)} ${bottom.toFixed(1)} L${(x - half).toFixed(1)} ${bottom.toFixed(1)} Z`;
  }
  return d;
}

// Bear: a pine forest under mountains and stars.
function Pines() {
  const back = [20, 60, 100, 140, 340, 372, 410, 448];
  const front: Array<[number, number]> = [[18, 132], [70, 108], [126, 84], [360, 90], [414, 118], [466, 136]];
  return (
    <>
      <Sky id="ls-pine-sky" />
      <Stars seed={51} count={22} top={64} />
      <path d="M0 120 L60 70 L104 98 L170 44 L230 96 L300 50 L360 92 L420 58 L480 104 V168 H0 Z" fill={FAR} />
      <path d="M170 44 L186 58 L176 56 L164 60 Z M300 50 L314 62 L302 60 L290 63 Z M420 58 L432 68 L422 66 L410 69 Z" fill="rgba(207,226,255,0.3)" />
      <g fill={MID}>{back.map((x) => <path key={x} d={pine(x, 150, 54 + (x % 3) * 10)} />)}</g>
      <path d={hill(152, 4, 6)} fill={DEEP} />
      <g fill={NEAR}>{front.map(([x, h]) => <path key={x} d={pine(x, 166, h)} />)}</g>
    </>
  );
}

// Cow: a meadow on rolling hills, a fence and a farm windmill turning slowly.
function Meadow() {
  const blades = Array.from({ length: 12 }, (_, i) => i * 30);
  return (
    <>
      <Sky id="ls-meadow-sky" />
      <Stars seed={61} count={16} top={60} />
      <Moon id="ls-meadow-moon" cx={70} cy={34} r={11} />
      <path d={hill(118, 10, 8)} fill={FAR} />
      <path d={hill(138, 8, 9)} fill={MID} />
      {/* Windmill. */}
      <g stroke={NEAR} strokeWidth="2.4" strokeLinecap="round" fill="none">
        <path d="M402 152 L414 64 L426 152 M405 128 H423 M408 104 H420 M406 128 L420 104 M422 128 L408 104" />
        <path d="M414 64 H446" />
      </g>
      <path d="M446 56 L460 64 L446 72 Z" fill={NEAR} />
      <g className="scene-spin" style={{ transformOrigin: "414px 62px" }}>
        <circle cx="414" cy="62" r="26" fill="none" stroke={NEAR} strokeWidth="1.6" />
        {blades.map((a) => (
          <path key={a} d="M414 62 L414 37 L419 38 Z" fill="#1d3760" transform={`rotate(${a} 414 62)`} />
        ))}
        <circle cx="414" cy="62" r="3" fill={PALE} fillOpacity="0.6" />
      </g>
      <path d={hill(152, 4, 10)} fill={DEEP} />
      {/* Fence. */}
      <g stroke={NEAR} strokeWidth="3" strokeLinecap="round">
        {[16, 50, 84, 118, 152].map((x) => <path key={x} d={`M${x} 160 V128`} />)}
        <path d="M10 136 H158 M10 148 H158" strokeWidth="2.2" />
      </g>
      <path d="M16 128 V160" stroke={RIM} strokeWidth="1" />
      <Grass seed={12} from={0} to={480} y={162} height={10} />
    </>
  );
}

// Fox: a thin-trunked forest at night with a crescent moon, a leaf drifting down.
function Forest() {
  const trunks: Array<[number, number, boolean]> = [
    [14, 9, true], [52, 5, false], [78, 7, true], [118, 4, false], [146, 6, false],
    [330, 5, false], [356, 8, true], [398, 4, false], [428, 9, true], [462, 6, false]
  ];
  const leaf = "M0 0 Q5 -5 10 0 Q5 5 0 0 Z";
  return (
    <>
      <Sky id="ls-forest-sky" />
      <Stars seed={71} count={16} top={50} />
      <Moon id="ls-forest-moon" cx={396} cy={34} r={14} crescent />
      {trunks.map(([x, w, near]) => (
        <g key={x}>
          <rect x={x} y={-6} width={w} height={GROUND + 10} rx={w / 2} fill={near ? NEAR : MID} />
          {near && (
            <>
              <rect x={x + w - 1.6} y={-6} width="1.2" height={GROUND + 10} fill={RIM} />
              <path d={`M${x + 1} 40h${w * 0.5}M${x + 2} 76h${w * 0.4}M${x + 1} 112h${w * 0.6}`} stroke="#0d1729" strokeWidth="2" strokeLinecap="round" />
            </>
          )}
        </g>
      ))}
      {/* Branches with a few leaves. */}
      <path d="M86 52 L120 34 M434 70 L400 52" stroke={NEAR} strokeWidth="2.4" strokeLinecap="round" />
      <g fill="#1d3760">
        <path d={leaf} transform="translate(110 36) rotate(-30)" />
        <path d={leaf} transform="translate(118 30) rotate(20)" />
        <path d={leaf} transform="translate(402 50) rotate(200)" />
      </g>
      <g className="scene-fall" fill="rgba(125,180,255,0.55)">
        <path d={leaf} transform="translate(130 40)" />
      </g>
      <g className="scene-fall scene-fall--late" fill="rgba(125,180,255,0.45)">
        <path d={leaf} transform="translate(372 30) rotate(40)" />
      </g>
      <path d={hill(GROUND, 3, 11)} fill={DEEP} />
      <g fill="#1d3760">
        {[[40, 162], [100, 158], [150, 163], [330, 161], [380, 158], [440, 163]].map(([x, y]) => (
          <path key={x} d={leaf} transform={`translate(${x} ${y}) rotate(${x % 50})`} />
        ))}
      </g>
    </>
  );
}

function wheat(x: number, base: number, h: number, lean: number): ReactNode {
  const tipX = x + lean;
  const tipY = base - h;
  const grains = [];
  for (let i = 0; i < 6; i++) {
    const t = i * 5;
    grains.push(
      <ellipse key={`l${i}`} cx={tipX - 2.6} cy={tipY + 4 + t} rx="2" ry="3.6" transform={`rotate(-24 ${tipX - 2.6} ${tipY + 4 + t})`} />,
      <ellipse key={`r${i}`} cx={tipX + 2.6} cy={tipY + 4 + t} rx="2" ry="3.6" transform={`rotate(24 ${tipX + 2.6} ${tipY + 4 + t})`} />
    );
  }
  return (
    <g key={x}>
      <path d={`M${x} ${base} Q${x + lean * 0.2} ${base - h * 0.5} ${tipX} ${tipY + 30}`} fill="none" stroke="currentColor" strokeWidth="1.6" />
      <ellipse cx={tipX} cy={tipY + 1} rx="1.8" ry="3.4" />
      {grains}
    </g>
  );
}

// Hamster: a wheat field under a big moon.
function Wheat() {
  const back = [24, 46, 66, 90, 112, 134, 344, 366, 388, 410, 432, 456];
  const front: Array<[number, number, number]> = [[10, 108, 6], [36, 94, -4], [62, 112, 8], [98, 88, 4], [130, 74, -6], [354, 80, 6], [384, 100, -4], [418, 90, 6], [448, 112, -8], [472, 96, 4]];
  return (
    <>
      <Sky id="ls-wheat-sky" />
      <Stars seed={81} count={14} top={50} />
      <Moon id="ls-wheat-moon" cx={98} cy={36} r={18} />
      <path d={hill(132, 6, 13)} fill={FAR} />
      <g className="scene-sway" style={{ color: MID }} fill={MID}>
        {back.map((x, i) => wheat(x, 150, 58 + (i % 3) * 8, (i % 2 ? 3 : -3)))}
      </g>
      <path d={hill(156, 3, 14)} fill={DEEP} />
      <g className="scene-sway scene-sway--slow" style={{ color: NEAR }} fill="#1d3760">
        {front.map(([x, h, lean]) => wheat(x, 166, h, lean))}
      </g>
      <g fill={PALE} fillOpacity="0.5">
        <ellipse cx="190" cy="163" rx="2.2" ry="1.4" /><ellipse cx="298" cy="164" rx="2.2" ry="1.4" /><ellipse cx="312" cy="161" rx="2" ry="1.3" />
      </g>
    </>
  );
}

// Lion: the savanna -- a huge low moon on the horizon, acacias, tall grass.
function Savanna() {
  const acacia = (x: number, base: number, s: number) => (
    <g transform={`translate(${x} ${base}) scale(${s})`}>
      <path d="M-2 0 L-1 -40 L-12 -58 M-1 -40 L10 -60 M0 -30 L-6 -48" fill="none" stroke="currentColor" strokeWidth="3.4" strokeLinecap="round" />
      <path d="M-44 -58 C-40 -70 -14 -74 0 -70 C16 -76 42 -70 46 -60 C40 -54 -38 -52 -44 -58 Z" />
    </g>
  );
  return (
    <>
      <Sky id="ls-sav-sky" cy={120} />
      <Stars seed={91} count={14} top={50} />
      <defs>
        <radialGradient id="ls-sav-sun" cx="240" cy="140" r="150" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#7db4ff" stopOpacity="0.3" />
          <stop offset="1" stopColor="#7db4ff" stopOpacity="0" />
        </radialGradient>
      </defs>
      <circle cx="240" cy="140" r="150" fill="url(#ls-sav-sun)" />
      <circle cx="240" cy="140" r="74" fill="rgba(163,200,255,0.18)" />
      <circle cx="240" cy="140" r="74" fill="none" stroke="rgba(207,226,255,0.35)" />
      <path d="M0 140 H480" stroke={RIM} strokeWidth="1" />
      <g style={{ color: MID }} fill={MID}>{acacia(150, 140, 0.6)}{acacia(352, 140, 0.5)}</g>
      <g style={{ color: NEAR }} fill={NEAR}>{acacia(64, 158, 1.1)}{acacia(430, 158, 0.95)}</g>
      <path d={hill(150, 2, 15)} fill={DEEP} />
      <g className="scene-sway scene-sway--slow"><Grass seed={16} from={0} to={480} y={160} height={18} color="#1b3359" /></g>
      <path d="M320 40 l5 3 5 -3 M340 30 l4 2.5 4 -2.5" fill="none" stroke={PALE} strokeOpacity="0.5" strokeWidth="1.2" strokeLinecap="round" />
    </>
  );
}

// Pig: a farmyard at night -- the barn, round hay bales, a puddle in front.
function Farm() {
  const bale = (cx: number, cy: number, r: number) => (
    <g key={cx}>
      <rect x={cx - r * 1.3} y={cy - r} width={r * 1.3} height={r * 2} fill={NEAR} />
      <circle cx={cx} cy={cy} r={r} fill="#1a3358" />
      <path d={`M${cx} ${cy} m${-r * 0.3} 0 a${r * 0.3} ${r * 0.3} 0 1 1 ${r * 0.6} 0 a${r * 0.55} ${r * 0.55} 0 1 1 ${-r * 1.1} 0 a${r * 0.8} ${r * 0.8} 0 1 1 ${r * 1.6} 0`} fill="none" stroke="rgba(125,180,255,0.3)" strokeWidth="1.2" />
    </g>
  );
  return (
    <>
      <Sky id="ls-farm-sky" />
      <Stars seed={101} count={16} top={56} />
      <Moon id="ls-farm-moon" cx={322} cy={30} r={10} />
      <path d={hill(130, 8, 17)} fill={FAR} />
      {/* Barn. */}
      <path d="M14 152 V84 L44 58 H104 L134 84 V152 Z" fill={NEAR} />
      <path d="M14 84 L44 58 H104 L134 84" fill="none" stroke={RIM} strokeWidth="1" />
      <path d="M54 152 V108 H94 V152 M54 108 L94 152 M94 108 L54 152" fill="none" stroke="#24467a" strokeWidth="2" />
      <rect x="66" y="74" width="16" height="16" rx="2" fill="rgba(163,200,255,0.35)" className="scene-twinkle-slow" />
      <path d={hill(152, 3, 18)} fill={DEEP} />
      {bale(392, 138, 16)}
      {bale(440, 142, 13)}
      {bale(420, 116, 12)}
      {/* Puddle. */}
      <ellipse cx="240" cy="162" rx="104" ry="7" fill="rgba(79,148,255,0.16)" />
      <path d="M170 162 h20 M280 163 h26" stroke="rgba(207,226,255,0.3)" strokeWidth="1.2" strokeLinecap="round" />
      <Grass seed={18} from={0} to={150} y={164} height={9} />
      <Grass seed={19} from={340} to={480} y={164} height={9} />
    </>
  );
}

// Rabbit: a vegetable garden under the full moon, carrot tops in the rows.
function Garden() {
  const tuft = (x: number, y: number, s: number) => (
    <g key={`${x}-${y}`} transform={`translate(${x} ${y}) scale(${s})`}>
      <path d="M0 0 C-2 -8 -9 -14 -12 -20 M0 0 C0 -10 1 -18 2 -26 M0 0 C3 -8 9 -13 13 -18" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" />
      <path d="M-4 0 Q0 6 4 0 Z" fill={PALE} fillOpacity="0.35" />
    </g>
  );
  return (
    <>
      <Sky id="ls-garden-sky" />
      <Stars seed={111} count={14} top={56} />
      <Moon id="ls-garden-moon" cx={390} cy={44} r={22} />
      <g fill="rgba(125,180,255,0.18)">
        <circle cx="382" cy="38" r="4" /><circle cx="396" cy="52" r="3" /><circle cx="400" cy="36" r="2" />
      </g>
      {/* A picket fence far back. */}
      <g fill={MID}>
        {Array.from({ length: 20 }, (_, i) => i * 24 + 4).filter((x) => x < 168 || x > 316).map((x) => (
          <path key={x} d={`M${x} 136 V112 L${x + 5} 106 L${x + 10} 112 V136 Z`} />
        ))}
        <rect x="0" y="118" width="170" height="3" />
        <rect x="314" y="118" width="166" height="3" />
      </g>
      <path d={hill(136, 4, 20)} fill="#0e1a30" />
      {/* Rows of soil with carrot tops. */}
      <path d="M0 146 Q120 138 240 146 T480 146 V168 H0 Z" fill={DEEP} />
      <path d="M0 146 Q120 138 240 146 T480 146" fill="none" stroke={RIM} strokeWidth="1" />
      <g className="scene-sway" style={{ color: "#1f3c68" }}>
        {[22, 60, 98, 136, 350, 388, 426, 462].map((x) => tuft(x, 146 - Math.sin((x / 480) * Math.PI * 2) * 3, 0.85))}
      </g>
      <g style={{ color: MID }}>
        {[40, 80, 118, 368, 406, 444].map((x) => tuft(x, 136, 0.55))}
      </g>
    </>
  );
}

// Raccoon: the city at night -- a skyline with lit windows, a street lamp
// and a bin at the kerb.
function City() {
  const rnd = seeded(121);
  const building = (x: number, w: number, h: number, fill: string, lit: number) => {
    const windows: ReactNode[] = [];
    for (let wy = GROUND - h + 10; wy < GROUND - 12; wy += 13) {
      for (let wx = x + 6; wx < x + w - 8; wx += 11) {
        const on = rnd() < lit;
        windows.push(
          <rect
            key={`${wx}-${wy}`}
            className={on && rnd() < 0.2 ? "scene-twinkle-slow" : undefined}
            x={wx}
            y={wy}
            width="5"
            height="7"
            rx="1"
            fill={on ? "rgba(163,200,255,0.55)" : "rgba(125,180,255,0.08)"}
          />
        );
      }
    }
    return (
      <g key={x}>
        <rect x={x} y={GROUND - h} width={w} height={h} fill={fill} />
        {windows}
      </g>
    );
  };
  return (
    <>
      <Sky id="ls-city-sky" />
      <Stars seed={122} count={10} top={36} />
      <Moon id="ls-city-moon" cx={300} cy={26} r={9} />
      {[[0, 40, 96], [44, 30, 120], [80, 44, 84], [128, 34, 106], [330, 38, 112], [372, 30, 90], [406, 42, 128], [452, 30, 100]].map(([x, w, h]) =>
        building(x, w, h, "#111f38", 0.18)
      )}
      {[[-6, 52, 72], [52, 40, 56], [384, 44, 64], [432, 54, 80]].map(([x, w, h]) => building(x, w, h, NEAR, 0.32))}
      {/* Street lamp. */}
      <path d="M160 160 V66 Q160 56 170 56 H182" fill="none" stroke={NEAR} strokeWidth="3" strokeLinecap="round" />
      <path d="M176 56 h14 l-3 6 h-8 Z" fill="#1d3760" />
      <path d="M183 62 L150 160 H218 Z" fill="rgba(163,200,255,0.07)" />
      <circle cx="183" cy="63" r="3" fill={LIGHT} />
      <rect x="0" y={GROUND} width={SCENE_W} height={SCENE_H - GROUND} fill={DEEP} />
      <rect x="0" y={GROUND} width={SCENE_W} height="1" fill={RIM} />
      {/* The bin. */}
      <path d="M328 160 L324 122 H356 L352 160 Z" fill={NEAR} />
      <rect x="320" y="116" width="40" height="6" rx="3" fill="#1d3760" />
      <path d="M332 128 L334 154 M340 128 V154 M348 128 L346 154" stroke="#0f1b31" strokeWidth="1.6" strokeLinecap="round" />
    </>
  );
}

const SCENES: Record<string, () => ReactNode> = {
  panda: Bamboo,
  koala: Eucalyptus,
  frog: Swamp,
  owl: Library,
  bear: Pines,
  "cow-face": Meadow,
  fox: Forest,
  hamster: Wheat,
  lion: Savanna,
  "pig-face": Farm,
  "rabbit-face": Garden,
  raccoon: City
};

export function LoginScene({ animal }: { animal: string }) {
  const Scene = SCENES[animal];
  if (!Scene) return null;
  return (
    <svg
      className="login-scene"
      viewBox={`0 0 ${SCENE_W} ${SCENE_H}`}
      preserveAspectRatio="xMidYMax slice"
      aria-hidden="true"
      focusable="false"
    >
      <Scene />
    </svg>
  );
}
