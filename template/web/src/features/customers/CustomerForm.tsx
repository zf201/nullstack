import { useMutation, useQueryClient } from "@tanstack/preact-query";
import type { InputHTMLAttributes, SubmitEventHandler } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { NewCustomer } from "../../api";
import { createCustomerMutation, listCustomersInfiniteQueryKey } from "../../api/@tanstack/preact-query.gen";
import { fieldErrors, messageFor } from "../../lib/problem";

const empty: NewCustomer = { name: "", email: "" };

export function CustomerForm() {
  const queryClient = useQueryClient();
  const [values, setValues] = useState(empty);
  const sending = useRef(false); // known at once, unlike isPending
  const create = useMutation({
    ...createCustomerMutation(),
    onSuccess: (_, { body: sent }) => {
      // The fields stay open while sending, so keep what was typed since.
      setValues((current) => (current.name === sent.name && current.email === sent.email ? empty : current));
      void queryClient.invalidateQueries({ queryKey: listCustomersInfiniteQueryKey() });
    },
    onSettled: () => {
      sending.current = false;
    },
  });
  const errors = fieldErrors(create.error);
  const message = create.isError ? messageFor(create.error, Object.keys(empty)) : "";

  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    form.current?.querySelector<HTMLInputElement>("[aria-invalid=true]")?.focus();
  }, [create.error]);

  const submit: SubmitEventHandler<HTMLFormElement> = (event) => {
    event.preventDefault();
    if (sending.current) return;
    sending.current = true;
    // From the form, because values may lack what was filled in just before.
    const data = new FormData(event.currentTarget);
    const text = (name: keyof NewCustomer) => {
      const value = data.get(name);
      return typeof value === "string" ? value : ""; // a file would be no text
    };
    create.mutate({ body: { name: text("name"), email: text("email") } });
  };

  return (
    <form ref={form} onSubmit={submit} class="space-y-4 rounded border border-gray-300 p-4">
      <div class="grid gap-4 sm:grid-cols-2">
        <Field
          label="Name"
          name="name"
          error={errors.name}
          value={values.name}
          onValue={(name) => setValues((current) => ({ ...current, name }))}
          maxLength={200}
        />
        <Field
          label="Email"
          name="email"
          type="email"
          error={errors.email}
          value={values.email}
          onValue={(email) => setValues((current) => ({ ...current, email }))}
          maxLength={254}
        />
      </div>
      {message && (
        <p role="alert" class="text-sm text-red-700">
          {message}
        </p>
      )}
      <div class="flex items-center gap-4">
        {/* Not disabled while sending, because that would drop the keyboard focus. */}
        <button type="submit" aria-disabled={create.isPending} class="rounded bg-blue-700 px-4 py-2 text-white aria-disabled:opacity-50">
          Add customer
        </button>
        {/* Always there, because screen readers announce only what changes in it. */}
        <p role="status" class="min-w-0 text-sm wrap-anywhere">
          {create.isSuccess && `${create.data.name} was added.`}
        </p>
      </div>
    </form>
  );
}

type FieldProps = InputHTMLAttributes<HTMLInputElement> & {
  label: string;
  error: string | undefined;
  onValue: (value: string) => void;
};

function Field({ label, error, onValue, ...input }: FieldProps) {
  const id = useId();
  const errorId = `${id}-error`;
  return (
    <div>
      <label for={id} class="block text-sm font-medium">
        {label}
      </label>
      <input
        {...input}
        onInput={(event) => onValue(event.currentTarget.value)}
        id={id}
        required
        autocomplete="off"
        aria-invalid={error !== undefined}
        aria-describedby={error === undefined ? undefined : errorId}
        class="mt-1 w-full rounded border border-gray-400 px-3 py-2 aria-invalid:border-red-700"
      />
      {error !== undefined && (
        <p id={errorId} class="mt-1 text-sm text-red-700">
          {error}
        </p>
      )}
    </div>
  );
}
