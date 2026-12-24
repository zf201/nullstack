import type { RefObject, SubmitEventHandler } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { fieldErrors, messageFor } from "./problem";

type Options<Values, Saved> = {
  initial: Values;
  /** Sends the values. What it throws is shown in the form, and the values stay. */
  save: (values: Values) => Promise<Saved>;
  onSaved: (saved: Saved) => void;
};

/** What FormDialog needs to know of a form. */
export type FormState = {
  /** What went wrong, except for errors that a field shows itself. */
  message: string;
  isBusy: boolean;
  /** Reports whether something was typed that is not saved. */
  isChanged: boolean;
  /** For the <form>. */
  props: { ref: RefObject<HTMLFormElement | null>; onSubmit: SubmitEventHandler<HTMLFormElement>; noValidate: true };
};

export type Form<Values> = FormState & {
  /** The props of the control for one value: <Input {...form.field("name")} /> */
  field: <Name extends keyof Values & string>(name: Name) => { name: Name; value: Values[Name]; onValue: (value: Values[Name]) => void };
  /** The server's message for each field: <Field error={form.errors.name}> */
  errors: { [Name in keyof Values]?: string };
};

/**
 * Connects a form with the API: it holds the values, sends them once however often
 * somebody clicks, puts the server's errors at their fields, moves the focus to the
 * first of them, and warns before the page is left with unsaved text. Every value
 * in initial needs a Field, or nobody sees its error.
 *
 * @example
 * const form = useForm({
 *   initial: { name: "" },
 *   save: (values) => create.mutateAsync({ body: values }),
 *   onSaved: (customer) => toast(`${customer.name} was added`),
 * });
 */
export function useForm<Values extends object, Saved>({ initial, save, onSaved }: Options<Values, Saved>): Form<Values> {
  const [values, setValues] = useState(initial);
  const latest = useRef(values); // known at once, unlike the state, as when a password manager fills in
  const [start] = useState(initial);
  const [error, setError] = useState<unknown>();
  const [isBusy, setIsBusy] = useState(false);
  const isSending = useRef(false); // known at once, too
  const element = useRef<HTMLFormElement>(null);

  const isChanged = Object.entries(start).some(([name, value]) => values[name as keyof Values] !== value);

  useEffect(() => {
    element.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus();
  }, [error]);

  useEffect(() => {
    if (!isChanged) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [isChanged]);

  const submit = async () => {
    if (isSending.current) return;
    isSending.current = true;
    setIsBusy(true);
    setError(undefined);
    let saved: Saved;
    try {
      saved = await save(latest.current);
    } catch (reason) {
      setError(reason);
      return;
    } finally {
      isSending.current = false;
      setIsBusy(false);
    }
    onSaved(saved);
  };

  return {
    field: (name) => ({
      name,
      value: values[name],
      onValue: (value) => {
        latest.current = { ...latest.current, [name]: value };
        setValues(latest.current);
      },
    }),
    errors: fieldErrors(error),
    message: error === undefined ? "" : messageFor(error, Object.keys(start)),
    isBusy,
    isChanged,
    props: {
      ref: element,
      noValidate: true, // the server says what is wrong, in one language and at the field
      onSubmit: (event) => {
        event.preventDefault();
        void submit();
      },
    },
  };
}
