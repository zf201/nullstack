import { invalid } from "./problem";
import { locale, texts } from "./texts";

/** The one currency of the app. */
const currency = "EUR";

// An amount is a whole number of the smallest unit, such as cents, in the table, in
// the API and here, because fractions such as 0.1 cannot be added up exactly.

const format = new Intl.NumberFormat(locale, { style: "currency", currency });
const digits = format.resolvedOptions().maximumFractionDigits ?? 2;
const symbol = format.formatToParts(0).find(({ type }) => type === "currency")?.value ?? currency;

/** Shows an amount: 123450 becomes "€1,234.50", and none "–". */
export function formatMoney(amount: number | null | undefined): string {
  return typeof amount === "number" ? format.format(amount / 10 ** digits) : "–";
}

/** An amount as a form shows it: 123450 becomes "1234.50". */
export const moneyText = (amount: number): string => (amount / 10 ** digits).toFixed(digits);

/**
 * Reads an amount that somebody typed into an <Input inputMode="decimal">. Before the
 * cents may be a comma or a point, so "12,50" and "12.50" are the same, and so are
 * "1.234,50", "1,234.50" and "1 234,50". But "1.234" and "1,234" are more than a thousand
 * to one person and about one to another. They are refused, as is a part of a cent: an
 * error of the field, as those of the API.
 */
export function parseMoney(field: string, text: string): number {
  const typed = text.replace(symbol, "").trim();
  if (typed === "") throw invalid([{ field, message: texts.form.isRequired }]);
  // The sign, the whole part with one kind of separator between thousands, and the rest.
  const [, sign, whole = "", separator = "", point = "", rest = ""] = /^(-?)(\d+|\d{1,3}(?:([.,'’\s])\d{3})(?:\3\d{3})*)(?:([.,])(\d+))?$/.exec(typed) ?? [];
  const isAmbiguous = /[.,]/.test(separator) && (point === "" || point === separator);
  if (whole === "" || isAmbiguous || rest.length > digits) throw invalid([{ field, message: texts.form.noAmount(moneyText(123450)) }]);
  return Number(sign + whole.replace(/\D/g, "") + rest.padEnd(digits, "0"));
}
