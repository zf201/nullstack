import { cx } from "../lib/cx";

export type Tone = "neutral" | "accent" | "success" | "warning" | "danger";

const tones: Record<Tone, string> = {
  neutral: "bg-pressed text-ink-2",
  accent: "bg-accent-soft text-accent",
  success: "bg-success-soft text-success-ink",
  warning: "bg-warning-soft text-warning-ink",
  danger: "bg-danger-soft text-danger-ink",
};

/**
 * A short status of a record. The text says it, because not everybody sees the colour.
 *
 * @example
 * <Badge tone="success" dot>Paid</Badge>
 */
export function Badge({ tone = "neutral", dot, children }: { tone?: Tone; dot?: boolean; children: string }) {
  return (
    <span class={cx("inline-flex h-5 items-center gap-1 rounded-full px-2 text-xs font-medium whitespace-nowrap", tones[tone])}>
      {dot && <span class="size-1.5 rounded-full bg-current" />}
      {children}
    </span>
  );
}
