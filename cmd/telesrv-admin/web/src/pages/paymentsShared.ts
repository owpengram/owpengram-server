// Shared bits of the Payments page (PaymentsPage, PaymentProviders,
// provider settings panels, PaymentsPricing).

import { errorMessage } from "../api";
import type { PaymentProvider } from "../types";

// A provider settings panel (PaymentProviders.tsx looks it up by id).
export type ProviderPanelProps = { provider: PaymentProvider; onChanged: () => void };

export function conflictMessage(err: unknown): string | undefined {
  return /conflict|version/i.test(errorMessage(err)) ? "The payment settings were changed elsewhere meanwhile: reload the page and try again." : undefined;
}

// providerLabel names a provider id for lists (invoices keep the id).
export function providerLabel(id: string): string {
  return id === "nowpayments" ? "NOWPayments" : id;
}
