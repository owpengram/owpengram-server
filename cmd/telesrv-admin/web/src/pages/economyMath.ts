// Small arithmetic behind the Stars and Premium pages, kept apart from the
// components so it can be tested without a DOM.

// grantAllTotal is what "Grant to everyone" creates: accounts x Stars each.
export function grantAllTotal(accounts: number, perAccount: number): number {
  if (!Number.isFinite(accounts) || !Number.isFinite(perAccount) || accounts <= 0 || perAccount <= 0) return 0;
  return Math.floor(accounts) * Math.floor(perAccount);
}

// perMonthPrice is the plan price spread over its months, 0 when either is
// missing or not a positive number.
export function perMonthPrice(months: number, stars: number): number {
  if (!Number.isFinite(months) || !Number.isFinite(stars) || months <= 0 || stars <= 0) return 0;
  return stars / months;
}

export type PlanCheck = {
  // A plan for these months exists: the new card would overwrite it.
  monthsTaken: boolean;
  // Another plan already lasts this many days.
  daysTaken: boolean;
  // All required numbers are positive whole numbers.
  complete: boolean;
};

// checkNewPlan validates the "New plan" card against the existing plans.
export function checkNewPlan(
  existing: { Months: number; DurationDays: number }[],
  months: string,
  days: string,
  stars: string
): PlanCheck {
  const m = Number(months);
  const d = Number(days);
  const s = Number(stars);
  const positive = (n: number, raw: string) => raw.trim() !== "" && Number.isInteger(n) && n > 0;
  return {
    monthsTaken: positive(m, months) && existing.some((p) => p.Months === m),
    daysTaken: positive(d, days) && existing.some((p) => p.DurationDays === d),
    complete: positive(m, months) && positive(d, days) && positive(s, stars)
  };
}
