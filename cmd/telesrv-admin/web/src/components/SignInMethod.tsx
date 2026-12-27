import { Envelope, Smartphone, TriangleExclamation } from "@gravity-ui/icons";
import type { ReactNode } from "react";
import {
  SIGN_IN_PRESETS,
  needsSmtp,
  presetFor,
  sendsEmail,
  type SignInForm,
  type SmtpTLS
} from "../lib/signInPresets";
import type { AccountIdentity, SignInOverview } from "../types";
import { ChoiceCard, FieldRow, Segmented, Toggle, noAutofill } from "./settingsUi";

// SignInMethodForm draws the sign-in presets (lib/signInPresets.ts) as a
// pick-one plus the few settings each needs. It only edits the form; the
// Server Settings section and the first-run wizard each save it their own way.

const PRESET_ICONS: Record<AccountIdentity, ReactNode> = {
  phone: <Smartphone />,
  email: <Envelope />
};

export function SignInMethodForm({
  form,
  onChange,
  current
}: {
  form: SignInForm;
  onChange: (next: SignInForm) => void;
  // The method in effect now, marked on its card. Absent in the wizard.
  current?: AccountIdentity;
}) {
  const set = (patch: Partial<SignInForm>) => onChange({ ...form, ...patch });
  const setSmtp = (patch: Partial<SignInForm["smtp"]>) => onChange({ ...form, smtp: { ...form.smtp, ...patch } });
  const phone = form.method === "phone";
  const mail = sendsEmail(form);

  return (
    <div className="signin-form">
      <div className="choice-grid signin-methods">
        {SIGN_IN_PRESETS.map((preset) => (
          <ChoiceCard
            key={preset.id}
            active={form.method === preset.id}
            icon={PRESET_ICONS[preset.id]}
            title={preset.label}
            text={preset.summary}
            badge={current === preset.id ? "In use" : undefined}
            onClick={() => set({ method: preset.id })}
          />
        ))}
      </div>

      {/* "two": phone codes and a mail server at once. The wizard then sets
          the two groups side by side so the step still fits a laptop screen. */}
      <div className={`signin-groups ${phone && mail ? "two" : ""}`.trim()}>
        {phone ? (
          <div className="signin-group">
            <h3 className="signin-group-title">{"Phone codes"}</h3>
            <div className="settings-fields">
              <FieldRow
                title={"Code delivery"}
                tip={form.phoneDelivery === "development"
                  ? "No SMS is sent: every number accepts the same fixed code. For testing only."
                  : "A random code for every sign-in, handed to your SMS gateway through a signed webhook (docs/otp-delivery.md)."}
              >
                <Segmented
                  label={"Code delivery"}
                  value={form.phoneDelivery}
                  options={[
                    { value: "development", label: "Test mode" },
                    { value: "webhook", label: "SMS gateway" }
                  ]}
                  onChange={(v) => set({ phoneDelivery: v })}
                />
              </FieldRow>
              {form.phoneDelivery === "development" ? (
                <FieldRow title={"Test code"} tip={"Accepted for every phone number."}>
                  <input className="mono" value={form.devCode} onChange={(e) => set({ devCode: e.target.value })} placeholder={"12345"} inputMode="numeric" aria-label={"Test code"} name="signin-dev-code" {...noAutofill} />
                </FieldRow>
              ) : (
                <>
                  <FieldRow title={"Webhook URL"} tip={"Where the server POSTs each code for your gateway to send."}>
                    <input value={form.webhookURL} onChange={(e) => set({ webhookURL: e.target.value })} placeholder={"https://sms.example.com/otp"} aria-label={"Webhook URL"} name="signin-webhook-url" {...noAutofill} />
                  </FieldRow>
                  <FieldRow title={"Signing secret"} tip={"Shared with the gateway; every request is signed with it."}>
                    <input type="password" value={form.webhookSecret} onChange={(e) => set({ webhookSecret: e.target.value })} placeholder={"Shared secret"} aria-label={"Signing secret"} name="signin-webhook-secret" {...noAutofill} autoComplete="new-password" />
                  </FieldRow>
                </>
              )}
              <FieldRow
                title={"Require an email at sign-up"}
                tip={"New accounts, and accounts signing in without one, must add and confirm a login email. Their sign-in codes then go to that email."}
              >
                <Toggle checked={form.requireEmail} onChange={(v) => set({ requireEmail: v })} label={"Require an email at sign-up"} />
              </FieldRow>
            </div>
            {form.phoneDelivery === "development" && (
              <div className="signin-note warn">
                <TriangleExclamation />
                <span>{"In test mode anyone who knows a phone number can sign in to its account with the test code. Do not run a public server this way."}</span>
              </div>
            )}
          </div>
        ) : (
          <p className="signin-lead">
            {"Email sign-up and email sign-in are both on. Codes are sent from the mailbox below; the phone number of an email account is only a placeholder that nobody sees."}
          </p>
        )}

        {mail && (
          <div className="signin-group">
            <h3 className="signin-group-title">{"Mail server"}</h3>
            {needsSmtp(form) ? (
              <div className="settings-fields">
                <FieldRow title={"SMTP server"} tip={"Host name and port of the outgoing mail server."}>
                  <span className="unit-input">
                    <input value={form.smtp.host} onChange={(e) => setSmtp({ host: e.target.value })} placeholder={"smtp.example.com"} aria-label={"SMTP host"} name="signin-smtp-host" {...noAutofill} />
                    <input className="signin-port" value={form.smtp.port} onChange={(e) => setSmtp({ port: e.target.value })} placeholder={"587"} inputMode="numeric" aria-label={"SMTP port"} name="signin-smtp-port" {...noAutofill} />
                  </span>
                </FieldRow>
                <FieldRow title={"Encryption"} tip={"STARTTLS for port 587, TLS for 465. None only for a local test server."}>
                  <Segmented<SmtpTLS>
                    label={"Encryption"}
                    value={form.smtp.tls}
                    options={[
                      { value: "starttls", label: "STARTTLS" },
                      { value: "tls", label: "TLS" },
                      { value: "none", label: "None" }
                    ]}
                    onChange={(v) => setSmtp({ tls: v })}
                  />
                </FieldRow>
                <FieldRow title={"Username and password"} tip={"The mailbox the server signs in to on the SMTP server."}>
                  <span className="unit-input">
                    <input value={form.smtp.username} onChange={(e) => setSmtp({ username: e.target.value })} placeholder={"login@example.com"} aria-label={"SMTP username"} name="signin-smtp-user" {...noAutofill} />
                    <input type="password" value={form.smtp.password} onChange={(e) => setSmtp({ password: e.target.value })} placeholder={"Mailbox password"} aria-label={"SMTP password"} name="signin-smtp-password" {...noAutofill} autoComplete="new-password" />
                  </span>
                </FieldRow>
                <FieldRow title={"Sender"} tip={"The address and name the codes come from. Empty address = the username."}>
                  <span className="unit-input">
                    <input value={form.smtp.from} onChange={(e) => setSmtp({ from: e.target.value })} placeholder={"noreply@example.com"} aria-label={"Sender address"} name="signin-smtp-from" {...noAutofill} />
                    <input className="signin-sender-name" value={form.smtp.fromName} onChange={(e) => setSmtp({ fromName: e.target.value })} placeholder={"Name"} aria-label={"Sender name"} name="signin-smtp-from-name" {...noAutofill} />
                  </span>
                </FieldRow>
              </div>
            ) : (
              <p className="signin-lead">{"Email codes go to the OTP webhook (set under Advanced), so no mail server is needed here."}</p>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

// changeImpact explains what switching from `from` to `to` does to the
// accounts that exist, and whether the operator must acknowledge it.
export function changeImpact(
  from: AccountIdentity,
  form: SignInForm,
  counts: SignInOverview["accounts"] | undefined
): { lines: string[]; ack: boolean } {
  const to = form.method;
  if (from === to || !counts || counts.accounts === 0) return { lines: [], ack: false };
  const n = (count: number, one: string, many: string) => `${count.toLocaleString("en-US")} ${count === 1 ? one : many}`;
  const lines: string[] = [];
  if (to === "email") {
    lines.push("New accounts can only be created with an email.");
    if (counts.phone_with_email > 0) {
      lines.push(`${n(counts.phone_with_email, "phone account has", "phone accounts have")} a login email and keep signing in with codes sent there.`);
    }
    if (counts.phone_only > 0) {
      lines.push(
        form.phoneDelivery === "webhook"
          ? `${n(counts.phone_only, "phone account has", "phone accounts have")} no login email; they keep signing in with SMS codes from your gateway.`
          : `${n(counts.phone_only, "phone account has", "phone accounts have")} no login email and cannot sign in on a new device any more: the server sends no SMS. Devices already signed in stay signed in, and the account can add a login email there.`
      );
    }
  } else {
    lines.push("New accounts can only be created with a phone number.");
    if (counts.email_signup > 0) {
      lines.push(`${n(counts.email_signup, "account signed", "accounts signed")} up with an email and has no real phone number, so it cannot sign in on a new device any more. Devices already signed in stay signed in.`);
    }
  }
  const affected = to === "email" ? (form.phoneDelivery === "webhook" ? 0 : counts.phone_only) : counts.email_signup;
  return { lines, ack: affected > 0 };
}

export function presetLabel(id: AccountIdentity): string {
  return presetFor(id).label;
}
