// Which animal the sign-in card shows (LoginMascot draws it, LoginScenes its
// scene). Kept apart from the components so it can be tested without a DOM.

export const ANIMALS = [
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

export const LAST_ANIMAL_KEY = "owpengram.login.mascot";

type Store = Pick<Storage, "getItem" | "setItem">;

function browserStore(): Store | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    // Blocked storage throws on access.
    return null;
  }
}

// A different animal from the one shown last time in this browser, so a
// reload always brings someone new. ?animal=<name> on the sign-in URL shows
// that one instead (to look at a particular animal and its scene).
export function pickAnimal(search = "", store: Store | null = browserStore(), random: () => number = Math.random): string {
  const asked = new URLSearchParams(search).get("animal") ?? "";
  if ((ANIMALS as readonly string[]).includes(asked)) return asked;
  let last = "";
  try {
    last = store?.getItem(LAST_ANIMAL_KEY) ?? "";
  } catch {
    // Private mode or blocked storage: any animal will do.
  }
  const pool = ANIMALS.filter((name) => name !== last);
  const animal = pool[Math.floor(random() * pool.length)] ?? ANIMALS[0];
  try {
    store?.setItem(LAST_ANIMAL_KEY, animal);
  } catch {
    // Not remembering it only means it may repeat.
  }
  return animal;
}
