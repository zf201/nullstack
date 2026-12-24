import type { ComponentChildren } from "preact";
import { cx } from "../lib/cx";
import { Button } from "./Button";
import { Icon } from "./Icon";
import type { IconName } from "./icons";

type NoticeProps = {
  tone?: "info" | "warning" | "danger";
  title?: string;
  action?: { label: string; icon?: IconName; onClick: () => void; busy?: boolean };
  children?: ComponentChildren;
};

const tones = {
  info: { box: "border-line bg-panel", mark: "text-ink-2", icon: "info" },
  warning: {
    box: "border-[color-mix(in_oklab,var(--color-warning-ink)_35%,var(--color-line))] bg-warning-soft",
    mark: "text-warning-ink",
    icon: "triangle-alert",
  },
  danger: { box: "border-[color-mix(in_oklab,var(--color-danger-ink)_35%,var(--color-line))] bg-danger-soft", mark: "text-danger-ink", icon: "circle-alert" },
} as const;

/**
 * A message that stays where it matters: above a form, or in place of what could
 * not be loaded. For "it worked" use toast.
 *
 * @example
 * <Notice tone="danger" title="The orders could not be loaded" action={{ label: "Try again", onClick: retry }}>
 *   {messageFor(error)}
 * </Notice>
 */
export function Notice({ tone = "info", title, action, children }: NoticeProps) {
  const look = tones[tone];
  return (
    <div
      role={tone === "danger" ? "alert" : "status"}
      class={cx("flex items-start gap-x-2.5 gap-y-2 rounded-lg border px-3 py-2.5 max-sm:flex-wrap", look.box)}
    >
      <Icon name={look.icon} class={cx("mt-0.5", look.mark)} />
      <div class="min-w-0 flex-1 wrap-anywhere max-sm:basis-[calc(100%-26px)]">
        {title && <p class="font-medium">{title}</p>}
        {children}
      </div>
      {action && (
        <Button size="sm" icon={action.icon} busy={action.busy} onClick={action.onClick} class="max-sm:ml-6.5 sm:-my-0.5 sm:-mr-1">
          {action.label}
        </Button>
      )}
    </div>
  );
}
