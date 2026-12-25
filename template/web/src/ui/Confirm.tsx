import { createStore } from "../lib/store";
import { texts } from "../lib/texts";
import { Button } from "./Button";
import { Dialog } from "./Dialog";

type Question = {
  title: string;
  text?: string;
  /** Says what happens: "Delete customer", not "OK". */
  confirmLabel: string;
  cancelLabel?: string;
  danger?: boolean;
};

const asked = createStore<(Question & { id: number; answer: (yes: boolean) => void }) | null>(null);
let lastId = 0;

/**
 * Asks before something that cannot be undone. The focus starts on Cancel.
 *
 * @example
 * if (await confirm({ title: `Delete ${order.number}?`, text: "This cannot be undone.", confirmLabel: "Delete order", danger: true })) remove();
 */
export function confirm(question: Question): Promise<boolean> {
  asked.get()?.answer(false);
  return new Promise((answer) => asked.set({ ...question, id: ++lastId, answer }));
}

/** Asks whether what was typed may be lost. */
export function confirmDiscard(): Promise<boolean> {
  const { title, text, confirm: confirmLabel, cancel: cancelLabel } = texts.discard;
  return confirm({ title, text, confirmLabel, cancelLabel, danger: true });
}

/** Shows the question of confirm. AppShell has it already. */
export function Confirmer() {
  const question = asked.use();
  if (!question) return null;
  const { title, text, confirmLabel, cancelLabel = texts.cancel, danger, answer } = question;
  return (
    <Dialog
      key={question.id} // a second question opens while the first one fades out
      role="alertdialog"
      title={title}
      description={text}
      onClose={() => {
        answer(false); // changes nothing after a yes
        if (asked.get() === question) asked.set(null);
      }}
      footer={(close) => (
        <>
          <Button autofocus onClick={close}>
            {cancelLabel}
          </Button>
          <Button
            variant={danger ? "danger" : "primary"}
            onClick={() => {
              answer(true);
              close();
            }}
          >
            {confirmLabel}
          </Button>
        </>
      )}
    />
  );
}
