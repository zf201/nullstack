import type { ComponentChildren, RefObject } from "preact";
import { useId } from "preact/hooks";
import { cx } from "../lib/cx";
import type { FormState } from "../lib/form";
import { texts } from "../lib/texts";
import { Button } from "./Button";
import { Modal } from "./Modal";

type DialogProps = {
  title: string;
  description?: string;
  size?: "md" | "lg";
  role?: "alertdialog";
  /** Called once it has closed. Take it off the page then. */
  onClose: () => void;
  /** Asked before the reader closes it. With false it stays open. */
  canClose?: () => boolean | Promise<boolean>;
  closeOnOutside?: boolean;
  modalRef?: RefObject<HTMLDialogElement | null>;
  /** Makes the content a form. FormDialog does this. */
  form?: FormState["props"];
  /** The buttons, the main one last. */
  footer?: (close: () => void) => ComponentChildren;
  children?: ComponentChildren;
};

/**
 * A window above the page, on a phone a sheet from the bottom. It is open while it
 * is on the page, so it always starts fresh. For a form use FormDialog, and for a
 * question confirm.
 *
 * @example
 * {isOpen && (
 *   <Dialog title="Share" onClose={() => setIsOpen(false)} footer={(close) => <Button onClick={close}>Done</Button>}>
 *     <p>Everybody with the link can see this.</p>
 *   </Dialog>
 * )}
 */
export function Dialog({ title, description, size = "md", form, footer, children, ...modal }: DialogProps) {
  const titleId = useId();
  const isQuestion = modal.role === "alertdialog";
  const inside = "flex max-h-[calc(100dvh-34px)] flex-col";

  return (
    <Modal
      {...modal}
      labelledBy={titleId}
      class={cx(
        "sheet rounded-xl border border-line max-sm:w-full max-sm:max-w-full max-sm:rounded-b-none max-sm:border-x-0 max-sm:border-b-0",
        size === "md" ? "sm:w-110" : "sm:w-160",
      )}
    >
      {(close) => {
        const content = (
          <>
            <header class="flex items-start gap-3 px-5 pt-5 pb-4">
              <div class="min-w-0 flex-1 wrap-anywhere">
                <h2 id={titleId} class="text-base font-semibold tracking-[-0.01em]">
                  {title}
                </h2>
                {description && <p class="text-ink-2">{description}</p>}
              </div>
              {!isQuestion && <Button variant="ghost" size="sm" icon="x" label={texts.close} onClick={close} class="-mt-1 -mr-2" />}
            </header>
            {children && <div class="grid min-h-0 gap-4 overflow-y-auto px-5 pt-0.5 pb-5">{children}</div>}
            {footer && (
              <footer class="flex justify-end gap-2 border-t border-line bg-[color-mix(in_oklab,var(--color-panel)_60%,var(--color-raised))] px-5 py-3 max-sm:flex-col-reverse">
                {footer(close)}
              </footer>
            )}
          </>
        );
        return form ? (
          <form {...form} class={inside}>
            {content}
          </form>
        ) : (
          <div class={inside}>{content}</div>
        );
      }}
    </Modal>
  );
}
