import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { useLocation } from "preact-iso";
import type { Customer, CustomerEdit } from "../../api";
import {
  createCustomerMutation,
  getCustomerOptions,
  getCustomerQueryKey,
  listCustomersInfiniteQueryKey,
  updateCustomerMutation,
} from "../../api/@tanstack/preact-query.gen";
import { FormDialog } from "../../layouts/FormDialog";
import { useForm } from "../../lib/form";
import { saveRow } from "../../lib/list";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { Select } from "../../ui/Select";
import { Textarea } from "../../ui/Textarea";
import { toast } from "../../ui/Toast";
import { statusOptions } from "./StatusBadge";

// What the form holds. The version is the one that the reader has seen: with it, the
// API refuses an edit of what somebody else has changed since. A new customer has none.
const blank: CustomerEdit = { name: "", email: "", status: "lead", notes: "", version: 0 };
const editOf = ({ name, email, status, notes, version }: Customer): CustomerEdit => ({ name, email, status, notes, version });

/** Adds a customer, or changes the given one. */
export function CustomerForm({ customer, onClose }: { customer?: Customer | undefined; onClose: () => void }) {
  const { route } = useLocation();
  const queryClient = useQueryClient();
  const create = useMutation(createCustomerMutation());
  const update = useMutation(updateCustomerMutation());

  const form = useForm({
    initial: customer ? editOf(customer) : blank,
    save: ({ status, version, ...values }) =>
      customer ? update.mutateAsync({ path: { id: customer.id }, body: { ...values, status, version } }) : create.mutateAsync({ body: values }),
    reload: customer && (async () => editOf(await queryClient.fetchQuery(getCustomerOptions({ path: { id: customer.id } })))),
    onSaved: (saved) => {
      onClose();
      queryClient.setQueryData(getCustomerQueryKey({ path: { id: saved.id } }), saved);
      saveRow(queryClient, listCustomersInfiniteQueryKey(), saved);
      if (customer) toast(`${saved.name} was saved`);
      else toast(`${saved.name} was added`, { action: { label: "Open", run: () => route(`/customers/${saved.id}`) } });
    },
  });

  return (
    <FormDialog
      title={customer ? "Edit customer" : "New customer"}
      description={customer ? undefined : "A person or a company you work for."}
      submitLabel={customer ? "Save changes" : "Add customer"}
      form={form}
      onClose={onClose}
    >
      <Field label="Name" error={form.errors.name}>
        <Input {...form.field("name")} maxLength={200} />
      </Field>
      <Field label="Email" error={form.errors.email}>
        <Input {...form.field("email")} type="email" maxLength={254} />
      </Field>
      {customer && (
        <Field label="Status" error={form.errors.status}>
          <Select {...form.field("status")} options={statusOptions} />
        </Field>
      )}
      <Field label="Notes" optional error={form.errors.notes}>
        <Textarea {...form.field("notes")} maxLength={2000} />
      </Field>
    </FormDialog>
  );
}
