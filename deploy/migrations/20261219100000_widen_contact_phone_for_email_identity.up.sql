-- Email servers (release/EMAIL_IDENTITY_CONTRACT.md v2) keep the email a
-- viewer added a person by as an owner-local fact in contacts.contact_phone,
-- encoded like a login phone (domain.EncodeEmailPhone: "888" + escaped
-- address). Such a value can be far longer than the 32 chars sized for real
-- phone numbers; widen to the users.phone width (MaxEmailSignupPhoneLen).
-- Raising a varchar limit is a metadata-only change in Postgres.
ALTER TABLE public.contacts ALTER COLUMN contact_phone TYPE character varying(200);
