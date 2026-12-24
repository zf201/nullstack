import { useEffect, useState } from "preact/hooks";
import { createStore } from "../lib/store";
import { texts } from "../lib/texts";
import { Button } from "./Button";
import { Icon } from "./Icon";

type Options = { tone?: "done" | "error"; action?: { label: string; run: () => void } };
type Message = Options & { id: number; text: string };

const messages = createStore<Message[]>([]);
let lastId = 0;

/**
 * Says at the bottom of the screen that something worked, or that something failed
 * which the reader no longer looks at. An error stays until it is dismissed or the
 * next page opens. Inside a dialog use Notice.
 *
 * @example
 * toast("Ana Novak was added", { action: { label: "Open", run: () => route(`/customers/${id}`) } });
 * toast(messageFor(error), { tone: "error" });
 */
export function toast(text: string, options: Options = {}) {
  const others = messages.get().filter((message) => message.text !== text);
  messages.set([...others, { ...options, id: ++lastId, text }].slice(-3));
}

const dismiss = (id: number) => messages.set(messages.get().filter((message) => message.id !== id));

/** Takes the errors away, because the next page has nothing to do with them. */
export const dismissErrors = () => messages.set(messages.get().filter((message) => message.tone !== "error"));

/** Shows the messages of toast. AppShell has it already. */
export function Toaster() {
  // Always there, because screen readers announce only what changes in it.
  return (
    <div
      role="status"
      class="pointer-events-none fixed inset-x-0 bottom-6 z-40 grid justify-items-center gap-2 px-4 max-md:bottom-[calc(16px+env(safe-area-inset-bottom))]"
    >
      {messages.use().map((message) => (
        <ToastMessage key={message.id} {...message} />
      ))}
    </div>
  );
}

function ToastMessage({ id, text, tone = "done", action }: Message) {
  const [isRead, setIsRead] = useState(false); // by a pointer on it, or the focus in it
  const isError = tone === "error";

  useEffect(() => {
    if (isError || isRead) return;
    const timer = setTimeout(() => dismiss(id), action ? 10_000 : 5_000);
    return () => clearTimeout(timer);
  }, [id, isError, isRead, action]);

  return (
    <div
      role={isError ? "alert" : undefined}
      onPointerEnter={() => setIsRead(true)}
      onPointerLeave={() => setIsRead(false)}
      onFocusIn={() => setIsRead(true)}
      onFocusOut={() => setIsRead(false)}
      class="toast pointer-events-auto flex w-[min(380px,100%)] items-center gap-2.5 rounded-lg border border-line bg-raised py-1.5 pr-1.5 pl-3 shadow-dialog"
    >
      <Icon name={isError ? "circle-alert" : "circle-check"} class={isError ? "text-danger-ink" : "text-success-ink"} />
      <span class="min-w-0 flex-1 py-1 wrap-anywhere">{text}</span>
      {action && (
        <Button
          variant="plain"
          onClick={() => {
            dismiss(id);
            action.run();
          }}
          class="h-(--control-h-sm) px-2.5 font-medium text-accent hover:bg-hover"
        >
          {action.label}
        </Button>
      )}
      <Button variant="ghost" size="sm" icon="x" label={texts.dismiss} onClick={() => dismiss(id)} />
    </div>
  );
}
