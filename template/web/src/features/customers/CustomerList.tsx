import { useLocation } from "preact-iso";
import { useState } from "preact/hooks";
import type { Customer } from "../../api";
import { listCustomersInfiniteOptions } from "../../api/@tanstack/preact-query.gen";
import { ListPage } from "../../layouts/ListPage";
import { useFilters } from "../../lib/filters";
import { useList } from "../../lib/list";
import { Button } from "../../ui/Button";
import { Time } from "../../ui/Time";
import { CustomerForm } from "./CustomerForm";
import { StatusBadge, statusOptions } from "./StatusBadge";
import { useDeleteCustomer } from "./useDeleteCustomer";

/**
 * The page with all customers. ListPage takes care of loading, errors and an empty
 * list. The columns, the filters and what a row can do are here.
 */
export function CustomerList() {
  const { route } = useLocation();
  const filters = useFilters("search", "status");
  const search = filters.values.search;
  // An address can have any text, and one that is no choice would be an error of the
  // API.
  const status = statusOptions.find(({ value }) => value === filters.values.status)?.value;
  const list = useList(listCustomersInfiniteOptions({ query: { ...(search && { search }), ...(status && { status }) } }));
  // The open dialog, with the customer to change, or without one to add.
  const [form, setForm] = useState<{ customer?: Customer }>();
  const { remove } = useDeleteCustomer();

  return (
    <>
      <ListPage
        title="Customers"
        noun="customers"
        action={
          <Button variant="primary" icon="plus" shortcut="n" onClick={() => setForm({})}>
            New customer
          </Button>
        }
        list={list}
        filters={filters}
        choices={[{ name: "status", label: "Status", all: "All statuses", options: statusOptions }]}
        empty={{ icon: "users", title: "No customers yet", text: "Customers you add show up here, newest first." }}
        columns={[
          { header: "Name", cell: (customer) => customer.name },
          { header: "Email", cell: (customer) => customer.email, muted: true, hideBelow: "sm" },
          { header: "Status", cell: (customer) => <StatusBadge status={customer.status} />, hideBelow: "sm", width: "w-24" },
          { header: "Added", cell: (customer) => <Time value={customer.createdAt} />, muted: true, hideBelow: "md", width: "sm:w-37" },
        ]}
        secondary={(customer) => [<StatusBadge status={customer.status} />, customer.email]}
        rowHref={(customer) => `/customers/${customer.id}`}
        rowName={(customer) => customer.name}
        rowActions={(customer) => [
          { label: "Open", icon: "eye", onSelect: () => route(`/customers/${customer.id}`) },
          { label: "Edit", icon: "pencil", onSelect: () => setForm({ customer }) },
          { separator: true },
          { label: "Delete…", icon: "trash-2", danger: true, onSelect: () => remove(customer) },
        ]}
      />
      {form && <CustomerForm {...form} onClose={() => setForm(undefined)} />}
    </>
  );
}
