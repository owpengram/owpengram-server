import { describe, expect, it } from "vitest";
import { ENV, formFromEnv, needsSmtp, presetChanges, presetFor, type EnvValues } from "../src/lib/signInPresets";

const devPhone: EnvValues = {
  [ENV.emailSignup]: "false",
  [ENV.loginEmail]: "false",
  [ENV.requireEmail]: "false",
  [ENV.emailDelivery]: "smtp",
  [ENV.phoneDelivery]: "development",
  [ENV.devCode]: "12345",
  [ENV.smtpPort]: "587",
  [ENV.smtpTLS]: "starttls"
};

describe("sign-in presets", () => {
  it("reads the method from TELESRV_EMAIL_SIGNUP_ENABLE only", () => {
    expect(formFromEnv(devPhone).method).toBe("phone");
    expect(formFromEnv({ ...devPhone, [ENV.emailSignup]: "true" }).method).toBe("email");
  });

  it("writes nothing when the form matches .env", () => {
    expect(presetChanges(devPhone, formFromEnv(devPhone))).toEqual({});
  });

  it("email turns on email sign-up and login and writes the SMTP connection", () => {
    const form = { ...formFromEnv(devPhone), method: "email" as const };
    form.smtp = { ...form.smtp, host: "smtp.example.com", username: "bot@example.com", password: "pw", from: "", fromName: "Srv" };
    expect(needsSmtp(form)).toBe(true);
    expect(presetFor("email").problems(form)).toEqual([]);
    const out = presetChanges(devPhone, form);
    expect(out[ENV.emailSignup]).toBe("true");
    expect(out[ENV.loginEmail]).toBe("true");
    expect(out[ENV.smtpHost]).toBe("smtp.example.com");
    expect(out[ENV.smtpPassword]).toBe("pw");
    // Unchanged values are not sent; phone delivery is left as it was.
    expect(out).not.toHaveProperty(ENV.smtpPort);
    expect(out).not.toHaveProperty(ENV.phoneDelivery);
  });

  it("email without a mail server cannot be saved", () => {
    const form = { ...formFromEnv(devPhone), method: "email" as const };
    expect(presetFor("email").problems(form).length).toBeGreaterThan(0);
  });

  it("email keeps codes on the OTP webhook when Advanced routed them there", () => {
    const values = { ...devPhone, [ENV.emailDelivery]: "webhook" };
    const form = { ...formFromEnv(values), method: "email" as const };
    expect(needsSmtp(form)).toBe(false);
    expect(presetFor("email").problems(form)).toEqual([]);
    expect(presetChanges(values, form)).toEqual({ [ENV.emailSignup]: "true", [ENV.loginEmail]: "true" });
  });

  it("phone with an SMS gateway needs the webhook URL and secret", () => {
    const form = { ...formFromEnv(devPhone), phoneDelivery: "webhook" as const };
    expect(presetFor("phone").problems(form).length).toBe(2);
    form.webhookURL = "https://sms.example.com/otp";
    form.webhookSecret = "s3cret";
    expect(presetFor("phone").problems(form)).toEqual([]);
    expect(presetChanges(devPhone, form)).toEqual({
      [ENV.phoneDelivery]: "webhook",
      [ENV.webhookURL]: "https://sms.example.com/otp",
      [ENV.webhookSecret]: "s3cret"
    });
  });

  it("requiring an email at sign-up turns on login emails and the setup step", () => {
    const form = { ...formFromEnv(devPhone), requireEmail: true };
    form.smtp = { ...form.smtp, host: "smtp.example.com", from: "noreply@example.com" };
    const out = presetChanges(devPhone, form);
    expect(out[ENV.loginEmail]).toBe("true");
    expect(out[ENV.requireEmail]).toBe("true");
    expect(out[ENV.emailSignup]).toBeUndefined();
  });

  it("switching email back to phone turns email sign-up off and keeps login emails", () => {
    const values = { ...devPhone, [ENV.emailSignup]: "true", [ENV.loginEmail]: "true", [ENV.smtpHost]: "smtp.example.com", [ENV.smtpFrom]: "a@example.com" };
    const form = { ...formFromEnv(values), method: "phone" as const };
    const out = presetChanges(values, form);
    expect(out).toEqual({ [ENV.emailSignup]: "false" });
  });
});
