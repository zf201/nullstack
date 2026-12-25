import { listCustomers } from "../../api";
import { FormDialog } from "../../layouts/FormDialog";
import { today } from "../../lib/dates";
import { useForm } from "../../lib/form";
import { parseWhole } from "../../lib/number";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { SearchPicker } from "../../ui/SearchPicker";
import { toast } from "../../ui/Toast";

// In a feature, these two are types from src/api.
export type Order = { id: string; customerId: string; customerName: string; dueOn: string; quantity: number };
export type OrderEdit = Pick<Order, "customerId" | "dueOn" | "quantity">;

/** What the controls hold. The names are those of the API, so that its errors find their fields. */
type Values = { customerId: { id: string; name: string } | null; dueOn: string; quantity: string };

const blank = (): Values => ({ customerId: null, dueOn: today(), quantity: "" });
const editOf = ({ customerId, customerName, dueOn, quantity }: Order): Values => ({
  customerId: { id: customerId, name: customerName },
  dueOn,
  quantity: String(quantity),
});

async function searchCustomers(search: string, signal: AbortSignal) {
  const { data } = await listCustomers({ query: search ? { search } : {}, signal, throwOnError: true });
  return data.items;
}

type OrderFormProps = { order?: Order | undefined; save: (order: OrderEdit) => Promise<Order>; onClose: () => void };

/** Adds an order, or changes the given one. */
export function OrderForm({ order, save, onClose }: OrderFormProps) {
  const form = useForm({
    initial: order ? editOf(order) : blank(),
    // The form has refused an empty customer by now.
    save: ({ customerId, dueOn, quantity }) => save({ customerId: customerId?.id ?? "", dueOn, quantity: parseWhole("quantity", quantity) }),
    onSaved: (saved) => {
      onClose();
      toast(`The order of ${saved.customerName} was saved`);
    },
  });

  return (
    <FormDialog title={order ? "Edit order" : "New order"} submitLabel={order ? "Save changes" : "Add order"} form={form} onClose={onClose}>
      <Field label="Customer" error={form.errors.customerId}>
        <SearchPicker {...form.field("customerId")} search={searchCustomers} itemLabel={({ name }) => name} itemHint={({ email }) => email} />
      </Field>
      <Field label="Due" error={form.errors.dueOn}>
        <Input {...form.field("dueOn")} type="date" />
      </Field>
      <Field label="Quantity" error={form.errors.quantity}>
        <Input {...form.field("quantity")} inputMode="numeric" />
      </Field>
    </FormDialog>
  );
}
