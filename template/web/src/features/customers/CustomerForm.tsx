import { useMutation, useQueryClient } from "@tanstack/preact-query";
import { useLocation } from "preact-iso";
import type { Customer } from "../../api";
import { createCustomerMutation, getCustomerQueryKey, listCustomersInfiniteQueryKey, updateCustomerMutation } from "../../api/@tanstack/preact-query.gen";
import { FormDialog } from "../../layouts/FormDialog";
import { useForm } from "../../lib/form";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { Select } from "../../ui/Select";
import { Textarea } from "../../ui/Textarea";
import { toast } from "../../ui/Toast";
import { statusOptions } from "./StatusBadge";

/** Adds a customer, or changes the given one. */
export function CustomerForm({ customer, onClose }: { customer?: Customer | undefined; onClose: () => void }) {
  const { route } = useLocation();
  const queryClient = useQueryClient();
  const create = useMutation(createCustomerMutation());
  // Also after an error: if somebody else was faster, the form then opens with their change.
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: listCustomersInfiniteQueryKey() });
    if (customer) void queryClient.invalidateQueries({ queryKey: getCustomerQueryKey({ path: { id: customer.id } }) });
  };
  const update = useMutation({ ...updateCustomerMutation(), onError: refresh });

  const { name, email, status, notes } = customer ?? { name: "", email: "", status: "lead", notes: "" };
  const form = useForm({
    initial: { name, email, status, notes },
    save: ({ status, ...values }) =>
      customer
        ? update.mutateAsync({ path: { id: customer.id }, body: { ...values, status, version: customer.version } })
        : create.mutateAsync({ body: values }),
    onSaved: (saved) => {
      onClose();
      refresh();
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
