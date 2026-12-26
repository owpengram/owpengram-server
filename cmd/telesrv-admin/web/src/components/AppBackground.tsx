// The product's background, as on owpengram.org: one still, soft light from
// the top and a faint grid that fades out (drawn in 09-site.css). Nothing
// moves -- no drifting orbs, no floating icons -- so the dense pages stay calm.
//
// One component for every place it appears -- the sign-in screen, the
// first-run wizard and the workspace behind every page -- so they cannot drift
// apart.
export function AppBackground({ className = "" }: { className?: string }) {
  return <div className={`app-background ${className}`.trim()} aria-hidden="true" />;
}
