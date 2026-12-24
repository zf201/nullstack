import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { useBack } from "../lib/back";
import type { FormState } from "../lib/form";
import { useAskToLeave } from "../lib/leave";
import { texts } from "../lib/texts";
import { Button } from "../ui/Button";
import { confirm } from "../ui/Confirm";
import { Dialog } from "../ui/Dialog";
import { Notice } from "../ui/Notice";

type FormDialogProps = {
  title: string;
  description?: string;
  /** Says what happens: "Add customer", not "OK". */
  submitLabel: string;
  /** From useForm. */
  form: FormState;
  onClose: () => void;
  size?: "md" | "lg";
  children: ComponentChildren;
};

/**
 * A form of up to about five fields in a dialog, for adding and changing a record.
 * It asks before unsaved text is lost, and stays open while it saves. Take it off
 * the page in onClose, and in onSaved of the form.
 *
 * @example
 * <FormDialog title="New order" submitLabel="Add order" form={form} onClose={onClose}>
 *   <Field label="Number" error={form.errors.number}>
 *     <Input {...form.field("number")} />
 *   </Field>
 * </FormDialog>
 */
export function FormDialog({ title, description, submitLabel, form, onClose, size, children }: FormDialogProps) {
  const latest = useRef(form);
  latest.current = form;
  const dialog = useRef<HTMLDialogElement>(null);
  const notice = useRef<HTMLDivElement>(null);
  useEffect(() => notice.current?.scrollIntoView({ block: "nearest" }), [form.notice?.text]);
  useBack(() => void dialog.current?.dispatchEvent(new Event("cancel"))); // the same as Escape

  const canClose = () => {
    if (latest.current.isBusy) return false;
    if (!latest.current.isChanged) return true;
    const { title, text, confirm: confirmLabel, cancel: cancelLabel } = texts.discard;
    return confirm({ title, text, confirmLabel, cancelLabel, danger: true });
  };

  useAskToLeave({
    isUnsaved: () => latest.current.isBusy || latest.current.isChanged,
    ask: async () => {
      if (!(await canClose())) return false;
      onClose();
      return true;
    },
  });

  return (
    <Dialog
      title={title}
      description={description}
      size={size}
      onClose={onClose}
      modalRef={dialog}
      canClose={canClose}
      closeOnOutside={false}
      form={form.props}
      footer={(close) => (
        <>
          <Button onClick={close}>{texts.cancel}</Button>
          <Button type="submit" variant="primary" busy={form.isBusy}>
            {submitLabel}
          </Button>
        </>
      )}
    >
      {form.notice && (
        <div ref={notice}>
          <Notice tone={form.notice.tone} action={form.notice.action}>
            {form.notice.text}
          </Notice>
        </div>
      )}
      {children}
    </Dialog>
  );
}
