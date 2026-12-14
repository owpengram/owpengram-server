// Sign-in method presets: a thin layer over the .env keys that decide how
// people create an account and sign in. A preset only chooses values for those
// keys; saving sends them through the ordinary update-server-env action, so
// the server reads exactly the configuration it always did. Every other key
// keeps its value, and the detailed knobs stay editable under Advanced.
//
// Which preset is in effect is read back from the same keys -- there is no
// stored "preset" value. TELESRV_EMAIL_SIGNUP_ENABLE is the one that says
// whether accounts are email or phone accounts; the server derives its
// owpengram_identity app config from it, so the apps always agree with what
// this page shows.
import type { AccountIdentity, EnvGroup } from "../types";

export const ENV = {
  emailSignup: "TELESRV_EMAIL_SIGNUP_ENABLE",
  loginEmail: "TELESRV_LOGIN_EMAIL_ENABLE",
  requireEmail: "TELESRV_LOGIN_EMAIL_REQUIRE_SETUP",
  emailDelivery: "TELESRV_EMAIL_CODE_DELIVERY_PROVIDER",
  phoneDelivery: "TELESRV_PHONE_CODE_DELIVERY_PROVIDER",
  devCode: "TELESRV_DEV_AUTH_CODE",
  webhookURL: "TELESRV_OTP_WEBHOOK_URL",
  webhookSecret: "TELESRV_OTP_WEBHOOK_SECRET",
  smtpHost: "TELESRV_SMTP_HOST",
  smtpPort: "TELESRV_SMTP_PORT",
  smtpUsername: "TELESRV_SMTP_USERNAME",
  smtpPassword: "TELESRV_SMTP_PASSWORD",
  smtpFrom: "TELESRV_SMTP_FROM",
  smtpFromName: "TELESRV_SMTP_FROM_NAME",
  smtpTLS: "TELESRV_SMTP_TLS"
} as const;

// The .env groups the presets cover. Server Settings lists them under the
// Sign-in method's Advanced disclosure instead of as sections of their own.
export function isSignInGroup(group: EnvGroup): boolean {
  return group.fields.some((f) =>
    f.key === ENV.phoneDelivery || f.key === ENV.emailSignup || f.key === ENV.smtpHost
  );
}

export type EnvValues = Record<string, string>;

// envValues flattens the groups into key -> effective value (the .env value,
// else the template default the server applies).
export function envValues(groups: EnvGroup[]): EnvValues {
  const out: EnvValues = {};
  for (const group of groups) {
    for (const f of group.fields) {
      out[f.key] = f.value !== "" ? f.value : f.enabled_by_default ? f.default_value : "";
    }
  }
  return out;
}

function on(values: EnvValues, key: string): boolean {
  return (values[key] ?? "").trim().toLowerCase() === "true";
}

export type SmtpTLS = "starttls" | "tls" | "none";

export type SmtpForm = {
  host: string;
  port: string;
  username: string;
  password: string;
  from: string;
  fromName: string;
  tls: SmtpTLS;
};

export type SignInForm = {
  method: AccountIdentity;
  // Phone codes: a fixed development code, or real random codes handed to an
  // SMS gateway through the OTP webhook.
  phoneDelivery: "development" | "webhook";
  devCode: string;
  webhookURL: string;
  webhookSecret: string;
  // Phone accounts must bind a login email at sign-up (Telegram's
  // "set up a login email" step, sentCodeTypeSetUpEmailRequired).
  requireEmail: boolean;
  // Read-only here: whether phone accounts may already bind a login email
  // (set under Advanced), and how email codes are delivered.
  loginEmailOn: boolean;
  emailDelivery: "smtp" | "webhook";
  smtp: SmtpForm;
};

export function formFromEnv(values: EnvValues): SignInForm {
  const tls = (values[ENV.smtpTLS] || "starttls").toLowerCase();
  return {
    method: on(values, ENV.emailSignup) ? "email" : "phone",
    phoneDelivery: values[ENV.phoneDelivery] === "webhook" ? "webhook" : "development",
    devCode: values[ENV.devCode] ?? "",
    webhookURL: values[ENV.webhookURL] ?? "",
    webhookSecret: values[ENV.webhookSecret] ?? "",
    requireEmail: on(values, ENV.requireEmail),
    loginEmailOn: on(values, ENV.loginEmail),
    emailDelivery: values[ENV.emailDelivery] === "webhook" ? "webhook" : "smtp",
    smtp: {
      host: values[ENV.smtpHost] ?? "",
      port: values[ENV.smtpPort] || "587",
      username: values[ENV.smtpUsername] ?? "",
      password: values[ENV.smtpPassword] ?? "",
      from: values[ENV.smtpFrom] ?? "",
      fromName: values[ENV.smtpFromName] ?? "",
      tls: tls === "tls" || tls === "none" ? tls : "starttls"
    }
  };
}

// Whether codes go out by email under this form, so the mail server is needed.
export function sendsEmail(form: SignInForm): boolean {
  return form.method === "email" || form.requireEmail || form.loginEmailOn;
}

// Whether the panel asks for the SMTP connection: email codes go out and the
// operator has not routed them to the OTP webhook under Advanced.
export function needsSmtp(form: SignInForm): boolean {
  return sendsEmail(form) && form.emailDelivery === "smtp";
}

function smtpEnv(form: SignInForm): EnvValues {
  if (!needsSmtp(form)) return {};
  const s = form.smtp;
  return {
    [ENV.smtpHost]: s.host.trim(),
    [ENV.smtpPort]: s.port.trim(),
    [ENV.smtpUsername]: s.username.trim(),
    [ENV.smtpPassword]: s.password,
    [ENV.smtpFrom]: s.from.trim(),
    [ENV.smtpFromName]: s.fromName.trim(),
    [ENV.smtpTLS]: s.tls
  };
}

function smtpProblems(form: SignInForm): string[] {
  if (!needsSmtp(form)) return [];
  const out: string[] = [];
  const s = form.smtp;
  if (!s.host.trim()) out.push("Enter the mail server (SMTP host).");
  const port = Number(s.port.trim());
  if (!Number.isInteger(port) || port < 1 || port > 65535) out.push("The SMTP port must be a number from 1 to 65535.");
  if (!s.from.trim() && !s.username.trim()) out.push("Enter the sender address (or at least the SMTP username).");
  return out;
}

export type SignInPreset = {
  id: AccountIdentity;
  label: string;
  summary: string;
  // The .env values this preset sets. Keys it leaves out keep their value.
  env: (form: SignInForm) => EnvValues;
  // What still has to be filled in before it can be saved.
  problems: (form: SignInForm) => string[];
};

const phonePreset: SignInPreset = {
  id: "phone",
  label: "Phone number",
  summary: "People sign up and sign in with a phone number and a code.",
  env: (form) => {
    const out: EnvValues = {
      [ENV.emailSignup]: "false",
      [ENV.phoneDelivery]: form.phoneDelivery,
      [ENV.requireEmail]: form.requireEmail ? "true" : "false"
    };
    // Requiring a login email needs login emails on. Turning the requirement
    // off leaves them as they are: accounts that bound one keep getting
    // their codes there.
    if (form.requireEmail) out[ENV.loginEmail] = "true";
    if (form.phoneDelivery === "development") {
      out[ENV.devCode] = form.devCode.trim();
    } else {
      out[ENV.webhookURL] = form.webhookURL.trim();
      out[ENV.webhookSecret] = form.webhookSecret;
    }
    return { ...out, ...smtpEnv(form) };
  },
  problems: (form) => {
    const out: string[] = [];
    if (form.phoneDelivery === "development" && !/^\d{4,10}$/.test(form.devCode.trim())) {
      out.push("The development code must be 4 to 10 digits.");
    }
    if (form.phoneDelivery === "webhook") {
      if (!/^https?:\/\/[^/\s@]+/i.test(form.webhookURL.trim())) out.push("Enter the SMS gateway webhook URL (http:// or https://).");
      if (!form.webhookSecret) out.push("Enter the webhook signing secret.");
    }
    return [...out, ...smtpProblems(form)];
  }
};

const emailPreset: SignInPreset = {
  id: "email",
  label: "Email",
  summary: "People sign up and sign in with an email address and a code sent there.",
  // Email sign-up and email login on; codes go out through the mail server.
  env: (form) => ({
    [ENV.emailSignup]: "true",
    [ENV.loginEmail]: "true",
    ...smtpEnv(form)
  }),
  problems: (form) => smtpProblems(form)
};

// The sign-in methods the panel offers, in display order. A new method (login
// and password, a recovery phrase) becomes one more entry here once the
// server supports it -- together with its value of AccountIdentity, which the
// server must then report in account_identity / owpengram_identity too.
export const SIGN_IN_PRESETS: SignInPreset[] = [phonePreset, emailPreset];

export function presetFor(id: AccountIdentity): SignInPreset {
  return SIGN_IN_PRESETS.find((p) => p.id === id) ?? phonePreset;
}

// presetChanges is what saving would write: the preset's values that differ
// from what .env reads now.
export function presetChanges(values: EnvValues, form: SignInForm): EnvValues {
  const wanted = presetFor(form.method).env(form);
  const out: EnvValues = {};
  for (const [key, value] of Object.entries(wanted)) {
    if ((values[key] ?? "") !== value) out[key] = value;
  }
  return out;
}
