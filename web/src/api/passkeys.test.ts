import { afterEach, describe, expect, it, vi } from "vitest";
import {
  base64urlToBuffer,
  bufferToBase64url,
  creationOptionsFromJSON,
  credentialToJSON,
  defaultPasskeyName,
  isPasskeyCancelled,
  passkeysSupported,
  passkeysUnsupportedReason,
  requestOptionsFromJSON,
} from "./passkeys";
import { stubPasskeys, unstubPasskeys } from "../test-utils";

afterEach(() => {
  vi.unstubAllGlobals();
  unstubPasskeys();
});

const bytes = (...b: number[]) => new Uint8Array(b).buffer;
const list = (b: BufferSource) => Array.from(new Uint8Array(b as ArrayBuffer));

describe("base64url", () => {
  it("round-trips bytes without padding or URL-unsafe characters", () => {
    const raw = bytes(251, 255, 254, 0, 1);
    expect(bufferToBase64url(raw)).toBe("-__-AAE");
    expect(list(base64urlToBuffer("-__-AAE"))).toEqual([251, 255, 254, 0, 1]);
    expect(list(base64urlToBuffer(""))).toEqual([]);
  });
});

describe("support", () => {
  it("needs a secure context and WebAuthn", () => {
    expect(passkeysSupported()).toBe(false);
    expect(passkeysUnsupportedReason()).toBe("Passkeys need HTTPS. Open BoxShip at its https:// address to add one.");
    vi.stubGlobal("isSecureContext", true);
    expect(passkeysUnsupportedReason()).toBe("This browser does not support passkeys.");
    stubPasskeys();
    expect(passkeysSupported()).toBe(true);
    expect(passkeysUnsupportedReason()).toBeNull();
  });
});

describe("options without the browser's JSON helpers", () => {
  it("decodes a sign-in request", () => {
    const o = requestOptionsFromJSON({
      challenge: "AQID",
      rpId: "boxship.test",
      userVerification: "preferred",
      allowCredentials: [{ type: "public-key", id: "BAU", transports: ["internal"] }],
    });
    expect(list(o.challenge)).toEqual([1, 2, 3]);
    expect(o.rpId).toBe("boxship.test");
    expect(o.userVerification).toBe("preferred");
    expect(list(o.allowCredentials![0].id)).toEqual([4, 5]);
    expect(o.allowCredentials![0].transports).toEqual(["internal"]);
  });

  it("decodes a registration request", () => {
    const o = creationOptionsFromJSON({
      challenge: "AQID",
      rp: { name: "BoxShip", id: "boxship.test" },
      user: { id: "Bwg", name: "bob", displayName: "Bob" },
      pubKeyCredParams: [{ type: "public-key", alg: -7 }],
      excludeCredentials: [{ type: "public-key", id: "BAU" }],
    });
    expect(list(o.challenge)).toEqual([1, 2, 3]);
    expect(list(o.user.id)).toEqual([7, 8]);
    expect(o.user.name).toBe("bob");
    expect(o.pubKeyCredParams).toEqual([{ type: "public-key", alg: -7 }]);
    expect(list(o.excludeCredentials![0].id)).toEqual([4, 5]);
  });

  it("uses the browser's helpers when it has them", () => {
    const parsed = { challenge: bytes(9) };
    vi.stubGlobal("PublicKeyCredential", { parseRequestOptionsFromJSON: () => parsed });
    expect(requestOptionsFromJSON({ challenge: "AQID" })).toBe(parsed);
  });
});

describe("credentialToJSON", () => {
  it("uses toJSON when the browser has it", () => {
    const json = { id: "x" };
    expect(credentialToJSON({ toJSON: () => json } as unknown as Credential)).toBe(json);
  });

  it("builds a sign-in answer by hand", () => {
    const credential = {
      id: "AQI",
      rawId: bytes(1, 2),
      type: "public-key",
      authenticatorAttachment: "platform",
      getClientExtensionResults: () => ({}),
      response: { clientDataJSON: bytes(3), authenticatorData: bytes(4), signature: bytes(5), userHandle: bytes(6) },
    };
    expect(credentialToJSON(credential as unknown as Credential)).toEqual({
      id: "AQI",
      rawId: "AQI",
      type: "public-key",
      authenticatorAttachment: "platform",
      clientExtensionResults: {},
      response: { clientDataJSON: "Aw", authenticatorData: "BA", signature: "BQ", userHandle: "Bg" },
    });
  });

  it("builds a registration answer by hand, also when toJSON throws", () => {
    const credential = {
      id: "AQI",
      rawId: bytes(1, 2),
      type: "public-key",
      toJSON: () => {
        throw new Error("not implemented");
      },
      getClientExtensionResults: () => ({ credProps: { rk: true } }),
      response: { clientDataJSON: bytes(3), attestationObject: bytes(7), getTransports: () => ["usb"] },
    };
    expect(credentialToJSON(credential as unknown as Credential)).toEqual({
      id: "AQI",
      rawId: "AQI",
      type: "public-key",
      clientExtensionResults: { credProps: { rk: true } },
      response: { clientDataJSON: "Aw", attestationObject: "Bw", transports: ["usb"] },
    });
  });
});

describe("helpers", () => {
  it("treats a closed sheet as a cancellation, other errors not", () => {
    expect(isPasskeyCancelled(new DOMException("x", "NotAllowedError"))).toBe(true);
    expect(isPasskeyCancelled(new DOMException("x", "AbortError"))).toBe(true);
    expect(isPasskeyCancelled(new DOMException("x", "SecurityError"))).toBe(false);
    expect(isPasskeyCancelled(new Error("x"))).toBe(false);
  });

  it("guesses a name from the device", () => {
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 27_0 like Mac OS X)" });
    expect(defaultPasskeyName()).toBe("iPhone");
    vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0", userAgentData: { platform: "macOS" } });
    expect(defaultPasskeyName()).toBe("Mac");
    vi.stubGlobal("navigator", { userAgent: "something else" });
    expect(defaultPasskeyName()).toBe("This device");
  });
});
