import type { RefObject, SubmitEventHandler } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { fieldErrors, invalid, isProblem, messageFor } from "./problem";
import { texts } from "./texts";

type Options<Values, Saved> = {
  initial: Values;
  /** Sends the values. What it throws is shown in the form, and the values stay. */
  save: (values: Values) => Promise<Saved>;
  onSaved: (saved: Saved) => void;
  /** Loads the record again, for when somebody else has changed it: a 409 whose code ends with _changed. */
  reload?: () => Promise<Values>;
};

/** What FormDialog needs to know of a form. */
export type FormState = {
  /** What to say above the fields: what went wrong, except for errors that a field shows itself. */
  notice: { tone: "danger" | "info"; text: string; action?: { label: string; onClick: () => void } } | null;
  readonly isBusy: boolean;
  /** Reports whether something was typed that is not saved. Like isBusy, it is true to the moment, also between two renders. */
  readonly isChanged: boolean;
  /** For the <form>. */
  props: { ref: RefObject<HTMLFormElement | null>; onSubmit: SubmitEventHandler<HTMLFormElement>; noValidate: true };
};

export type Form<Values> = FormState & {
  /** The props of the control for one value: <Input {...form.field("name")} /> */
  field: <Name extends keyof Values & string>(name: Name) => { name: Name; value: Values[Name]; onValue: (value: Values[Name]) => void };
  /** The message for each field, until somebody corrects it: <Field error={form.errors.name}> */
  errors: { [Name in keyof Values]?: string };
  /** Starts again from other values, such as those that another tab has saved. */
  restart: (values: Values) => void;
};

/**
 * Connects a form with the API: it holds the values, sends them once however often
 * somebody clicks, puts the server's errors at their fields, moves the focus to the
 * first of them, and warns before the page is left with unsaved text. With reload,
 * it can take over what somebody else has changed meanwhile.
 *
 * @example
 * const form = useForm({
 *   initial: { name: "" },
 *   save: (values) => create.mutateAsync({ body: values }),
 *   onSaved: (customer) => toast(`${customer.name} was added`),
 * });
 */
export function useForm<Values extends object, Saved>({ initial, save, onSaved, reload }: Options<Values, Saved>): Form<Values> {
  const [values, setValues] = useState(initial);
  const latest = useRef(values); // known at once, unlike the state, as when a password manager fills in
  const [start, setStart] = useState(initial);
  const latestStart = useRef(start);
  // With the names of the fields that are on the screen and so can show an error.
  const [problem, setProblem] = useState<{ error: unknown; fields: string[] }>();
  const [corrected, setCorrected] = useState<readonly string[]>([]);
  const [isReloaded, setIsReloaded] = useState(false);
  const [, setIsBusy] = useState(false);
  const isSending = useRef(false); // known at once, too
  const element = useRef<HTMLFormElement>(null);

  const names = Object.keys(start) as (keyof Values & string)[];
  const isChanged = names.some((name) => !isSame(values[name], start[name]));
  const startFrom = (next: Values) => {
    latestStart.current = next;
    setStart(next);
  };

  const isUnsaved = useRef((): boolean => false);
  isUnsaved.current = () => names.some((name) => !isSame(latest.current[name], latestStart.current[name]));

  useEffect(() => {
    element.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus();
  }, [problem]);

  useEffect(() => {
    if (!isChanged) return;
    const warn = (event: BeforeUnloadEvent) => {
      if (isUnsaved.current()) event.preventDefault(); // it may just have been saved
    };
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [isChanged]);

  const change = (next: Values) => {
    latest.current = next;
    setValues(next);
  };
  const show = (error: unknown) => {
    const controls = [...(element.current?.elements ?? [])];
    setProblem({ error, fields: controls.map((control) => control.getAttribute("name") ?? "").filter(Boolean) });
  };
  /** Runs one request at a time, and shows its error. */
  const run = async <Answer>(request: () => Promise<Answer>): Promise<{ answer: Answer } | undefined> => {
    if (isSending.current) return;
    isSending.current = true;
    setIsBusy(true);
    setProblem(undefined);
    setCorrected([]);
    setIsReloaded(false);
    try {
      return { answer: await request() };
    } catch (error) {
      show(error);
    } finally {
      isSending.current = false;
      setIsBusy(false);
    }
  };

  const submit = async () => {
    const sent = latest.current;
    const saved = await run(async () => {
      const wrong = unreadable(element.current);
      if (wrong.length > 0) throw invalid(wrong);
      return save(sent);
    });
    if (!saved) return;
    startFrom(sent);
    onSaved(saved.answer);
  };

  /** Takes over what others have changed, and keeps what was typed here. */
  const takeOver = async (load: () => Promise<Values>) => {
    const loaded = await run(load);
    if (!loaded) return;
    const newer = loaded.answer;
    const mine = names.filter((name) => !isSame(latest.current[name], start[name]));
    const both = mine.filter((name) => !isSame(newer[name], start[name]) && !isSame(newer[name], latest.current[name]));
    change({ ...newer, ...Object.fromEntries(mine.map((name) => [name, latest.current[name]])) });
    startFrom(newer);
    setIsReloaded(true);
    if (both.length > 0) show(invalid(both.map((field) => ({ field, message: texts.form.changedByOthers(asText(newer[field])) }))));
  };

  const error = problem?.error;
  const errors = fieldErrors(error);
  corrected.forEach((name) => delete errors[name]);

  const notice = (): FormState["notice"] => {
    const text = problem ? messageFor(error, problem.fields) : "";
    if (text === "") return isReloaded ? { tone: "info", text: texts.form.reloaded } : null;
    const isConflict = isProblem(error) && error.status === 409 && error.code.endsWith("_changed");
    if (!isConflict || !reload) return { tone: "danger", text };
    return { tone: "danger", text, action: { label: texts.form.reload, onClick: () => void takeOver(reload) } };
  };

  return {
    field: (name) => ({
      name,
      value: values[name],
      onValue: (value) => {
        change({ ...latest.current, [name]: value });
        if (errors[name] !== undefined) setCorrected([...corrected, name]);
      },
    }),
    errors,
    restart: (next) => {
      change(next);
      startFrom(next);
    },
    notice: notice(),
    get isBusy() {
      return isSending.current;
    },
    get isChanged() {
      return isUnsaved.current();
    },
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

/** Two records are the same if their IDs are. */
function isSame(a: unknown, b: unknown): boolean {
  const idOf = (value: unknown) => (typeof value === "object" && value !== null && "id" in value ? value.id : value);
  return Object.is(idOf(a), idOf(b));
}

function asText(value: unknown): string {
  if (typeof value === "object" && value !== null && "name" in value) return String(value.name);
  return typeof value === "string" || typeof value === "number" ? String(value) : "";
}

/**
 * Finds what the server cannot judge. Half a date and "12a" as a number look the same
 * as an empty field to the page. And an empty number would be sent as 0.
 */
function unreadable(form: HTMLFormElement | null): { field: string; message: string }[] {
  return [...(form?.elements ?? [])].flatMap((control) => {
    if (!(control instanceof HTMLInputElement) || !control.name || !control.willValidate) return [];
    const isNumber = control.type === "number";
    const isTypedNumber = /^(numeric|decimal)$/.test(control.getAttribute("inputmode") ?? "");
    const hasNoText = isNumber || isTypedNumber || /^(date|datetime-local|time|file)$/.test(control.type) || control.getAttribute("role") === "combobox";
    if (control.validity.badInput) return [{ field: control.name, message: isNumber ? texts.form.noNumber : texts.form.incomplete }];
    return control.validity.valueMissing && hasNoText ? [{ field: control.name, message: texts.form.isRequired }] : [];
  });
}
