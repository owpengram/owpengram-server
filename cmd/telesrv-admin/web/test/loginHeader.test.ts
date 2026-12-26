import { afterEach, describe, expect, it } from "vitest";
import { loginArtVariant } from "../src/components/LoginArt";
import { announceIdentityChange, IDENTITY_CHANGED_EVENT, tabTitle } from "../src/lib/browserTab";
import { ANIMALS, EYE_LINE, LAST_ANIMAL_KEY, pickAnimal } from "../src/lib/loginAnimals";

function memoryStore(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => void data.set(key, value),
    data
  };
}

describe("pickAnimal", () => {
  it("never repeats the animal shown last time and remembers the new one", () => {
    for (const last of ANIMALS) {
      for (const roll of [0, 0.5, 0.999]) {
        const store = memoryStore({ [LAST_ANIMAL_KEY]: last });
        const animal = pickAnimal("", store, () => roll);
        expect(animal).not.toBe(last);
        expect(ANIMALS).toContain(animal);
        expect(store.data.get(LAST_ANIMAL_KEY)).toBe(animal);
      }
    }
  });

  it("shows the animal named in ?animal= and ignores unknown names", () => {
    expect(pickAnimal("?animal=lion", memoryStore({ [LAST_ANIMAL_KEY]: "lion" }))).toBe("lion");
    expect(ANIMALS).toContain(pickAnimal("?animal=dragon", memoryStore()));
  });

  it("drops the frog, owl and koala, even when asked for or remembered", () => {
    expect(ANIMALS).toHaveLength(9);
    for (const removed of ["frog", "owl", "koala"]) {
      expect(ANIMALS).not.toContain(removed);
      expect(ANIMALS).toContain(pickAnimal(`?animal=${removed}`, memoryStore()));
      for (const roll of [0, 0.5, 0.999]) {
        const store = memoryStore({ [LAST_ANIMAL_KEY]: removed });
        const animal = pickAnimal("", store, () => roll);
        expect(ANIMALS).toContain(animal);
        expect(store.data.get(LAST_ANIMAL_KEY)).toBe(animal);
      }
    }
  });

  it("works without storage", () => {
    expect(ANIMALS).toContain(pickAnimal("", null));
  });
});

describe("loginArtVariant", () => {
  it("is the animal unless ?art=1", () => {
    expect(loginArtVariant("")).toBeNull();
    expect(loginArtVariant("?art=2")).toBeNull();
    expect(loginArtVariant("?art=1")).toBe(1);
  });
});

describe("browser tab", () => {
  const original = (globalThis as { window?: unknown }).window;
  afterEach(() => {
    (globalThis as { window?: unknown }).window = original;
  });

  it("names the server in the tab title", () => {
    expect(tabTitle("Kyiv Home")).toBe("Kyiv Home · Admin");
  });

  it("announces only the actions that change the name or the icon", () => {
    const target = new EventTarget();
    (globalThis as { window?: unknown }).window = target;
    let fired = 0;
    target.addEventListener(IDENTITY_CHANGED_EVENT, () => fired++);
    announceIdentityChange("/api/actions/set-server-identity");
    announceIdentityChange("/api/actions/upload-server-icon");
    announceIdentityChange("/api/actions/remove-server-icon");
    expect(fired).toBe(3);
    announceIdentityChange("/api/actions/set-welcome-message-templates");
    announceIdentityChange("/api/actions/upsert-verification-icon");
    expect(fired).toBe(3);
  });
});

describe("EYE_LINE", () => {
  it("has a believable eye line for every animal", () => {
    for (const animal of ANIMALS) {
      expect(EYE_LINE[animal]).toBeGreaterThan(0.1);
      expect(EYE_LINE[animal]).toBeLessThan(0.6);
    }
  });
});
