import { invalid } from "./problem";
import { texts } from "./texts";

// Numbers are typed into an <Input inputMode="numeric">, and not type="number": there
// each browser reads "1.000" and "12,50" in its own way, some of them as 1 and 1250.

/** Reads a whole number that somebody typed. What is none is an error of the field, as those of the API. */
export function parseWhole(field: string, text: string): number {
  const typed = text.trim();
  if (typed === "") throw invalid([{ field, message: texts.form.isRequired }]);
  if (!/^-?\d+$/.test(typed)) throw invalid([{ field, message: texts.form.noWhole }]);
  return Number(typed);
}
