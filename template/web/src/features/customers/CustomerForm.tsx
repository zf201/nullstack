import { useMutation, useQueryClient } from "@tanstack/preact-query";
import type { InputHTMLAttributes, SubmitEventHandler } from "preact";
import { useId, useRef, useState } from "preact/hooks";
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
    onSuccess: () => {
      setValues(empty);
      void queryClient.invalidateQueries({ queryKey: listCustomersInfiniteQueryKey() });
    },
    onSettled: () => {
      sending.current = false;
    },
  });
  const errors = fieldErrors(create.error);
  const message = create.isError ? messageFor(create.error, Object.keys(empty)) : "";

  const submit: SubmitEventHandler<HTMLFormElement> = (event) => {
    event.preventDefault();
    if (sending.current) return;
    sending.current = true;
    create.mutate({ body: values });
  };

  return (
    <form onSubmit={submit} class="space-y-4 rounded border border-gray-300 p-4">
      <div class="grid gap-4 sm:grid-cols-2">
        <Field
          label="Name"
          error={errors.name}
          value={values.name}
          onInput={(event) => setValues({ ...values, name: event.currentTarget.value })}
          maxLength={200}
        />
        <Field
          label="Email"
          type="email"
          error={errors.email}
          value={values.email}
          onInput={(event) => setValues({ ...values, email: event.currentTarget.value })}
          maxLength={254}
        />
      </div>
      {message && (
        <p role="alert" class="text-sm text-red-700">
          {message}
        </p>
      )}
      <button type="submit" disabled={create.isPending} class="rounded bg-blue-700 px-4 py-2 text-white disabled:opacity-50">
        Add customer
      </button>
    </form>
  );
}

type FieldProps = InputHTMLAttributes<HTMLInputElement> & { label: string; error: string | undefined };

function Field({ label, error, ...input }: FieldProps) {
  const id = useId();
  const errorId = `${id}-error`;
  return (
    <div>
      <label for={id} class="block text-sm font-medium">
        {label}
      </label>
      <input
        {...input}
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
