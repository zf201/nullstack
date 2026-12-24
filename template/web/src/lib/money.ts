import { locale } from "./texts";

/** The one currency of the app. */
const currency = "EUR";

// An amount is a whole number of the smallest unit, such as cents, in the table, in
// the API and here, because fractions such as 0.1 cannot be added up exactly.

const format = new Intl.NumberFormat(locale, { style: "currency", currency });
const digits = format.resolvedOptions().maximumFractionDigits ?? 2;

/** Shows an amount: 123450 becomes "€1,234.50", and none "–". */
export function formatMoney(amount: number | null | undefined): string {
  return typeof amount === "number" ? format.format(amount / 10 ** digits) : "–";
}

/** The amount that somebody typed into an <Input type="number">. */
export const parseMoney = (text: string): number => Math.round(Number(text) * 10 ** digits);

/** An amount as an <Input type="number"> shows it: 123450 becomes "1234.50". */
export const moneyText = (amount: number): string => (amount / 10 ** digits).toFixed(digits);
