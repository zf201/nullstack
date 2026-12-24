import type { ComponentChildren, RefObject } from "preact";
import { useId, useLayoutEffect, useRef } from "preact/hooks";
import { cx } from "../lib/cx";
import { isComposing } from "../lib/shortcuts";
import { openModals, Toaster } from "./Toast";

type ModalProps = {
  label?: string;
  labelledBy?: string;
  role?: "alertdialog";
  /** Called once it has closed. Take it off the page then. */
  onClose: () => void;
  /** Asked before the reader closes it. With false it stays open. */
  canClose?: () => boolean | Promise<boolean>;
  closeOnOutside?: boolean;
  modalRef?: RefObject<HTMLDialogElement | null>;
  class?: string;
  children: (close: () => void) => ComponentChildren;
};

/**
 * How everything behaves that opens above the page: the page behind it is out of
 * reach, Escape and a click outside close it, and the focus goes back to where it
 * was. It is open while it is on the page. Use Dialog, unless you need another
 * shape.
 *
 * @example
 * {isOpen && <Modal label="Preview" onClose={() => setIsOpen(false)}>{(close) => <Button onClick={close}>Close</Button>}</Modal>}
 */
export function Modal({ label, labelledBy, role, onClose, canClose, closeOnOutside = true, modalRef, class: className, children }: ModalProps) {
  const own = useRef<HTMLDialogElement>(null);
  const element = modalRef ?? own;
  const id = useId();
  const isAllowed = useRef(false);
  const isGone = useRef(false);
  const pressedOutside = useRef(false);

  useLayoutEffect(() => {
    const dialog = element.current;
    if (!dialog) return;
    openModals.set([...openModals.get(), id]);
    dialog.showModal();
    // The browser would take the first button, which closes the dialog.
    const first = dialog.querySelector<HTMLElement>("[autofocus], [aria-current=page]") ?? dialog.querySelector<HTMLElement>("input, select, textarea");
    first?.focus();
    return () => {
      isGone.current = true;
      openModals.set(openModals.get().filter((other) => other !== id));
      dialog.close(); // gives the focus back
    };
  }, [element, id]);

  const close = async () => {
    if (canClose && !(await canClose())) return;
    isAllowed.current = true;
    element.current?.close();
  };

  return (
    // It listens for the keyboard, too: Escape does the same as a click outside.
    // eslint-disable-next-line jsx-a11y-x/no-noninteractive-element-interactions
    <dialog
      ref={element}
      role={role}
      aria-label={label}
      aria-labelledby={labelledBy}
      class={cx("modal bg-raised text-ink shadow-dialog", className)}
      onKeyDown={(event) => {
        if (event.key !== "Escape" || event.defaultPrevented || isComposing(event)) return;
        event.preventDefault();
        void close();
      }}
      onCancel={(event) => {
        if (event.target !== event.currentTarget) return; // of a file input
        event.preventDefault(); // Back on a phone, for example
        void close();
      }}
      // Outside is where the dialog itself is hit, and none of its content. Text that
      // is selected from the inside out ends there, too, but does not start there.
      onPointerDown={(event) => (pressedOutside.current = event.target === event.currentTarget)}
      onClick={(event) => {
        if (closeOnOutside && pressedOutside.current && event.target === event.currentTarget) void close();
      }}
      onClose={(event) => {
        if (event.target !== event.currentTarget) return;
        if (canClose && !isAllowed.current && !isGone.current) {
          // Some browsers let a page refuse Back only once. It opens again, and asks.
          event.currentTarget.showModal();
          return void close();
        }
        const fading = event.currentTarget.getAnimations().map((animation) => animation.finished);
        void Promise.allSettled(fading).then(() => {
          if (!isGone.current) onClose();
        });
      }}
    >
      {children(() => void close())}
      <Toaster modal={id} />
    </dialog>
  );
}
