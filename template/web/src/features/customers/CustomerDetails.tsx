import { useQuery } from "@tanstack/preact-query";
import { useLocation } from "preact-iso";
import { useState } from "preact/hooks";
import type { Customer } from "../../api";
import { getCustomerOptions } from "../../api/@tanstack/preact-query.gen";
import { DetailPage } from "../../layouts/DetailPage";
import { Button } from "../../ui/Button";
import { Details } from "../../ui/Details";
import { Link } from "../../ui/Link";
import { Time } from "../../ui/Time";
import { CustomerForm } from "./CustomerForm";
import { StatusBadge } from "./StatusBadge";
import { useDeleteCustomer } from "./useDeleteCustomer";

export function CustomerDetails({ id }: { id: string }) {
  const { route } = useLocation();
  const query = useQuery(getCustomerOptions({ path: { id } }));
  const [edited, setEdited] = useState<Customer>();
  const { remove, isDeleting } = useDeleteCustomer();

  return (
    <>
      <DetailPage
        back={{ href: "/customers", label: "Customers" }}
        query={query}
        title={(customer) => customer.name}
        note={(customer) => <StatusBadge status={customer.status} />}
        actions={(customer) => (
          <>
            <Button icon="trash-2" busy={isDeleting} onClick={() => remove(customer, () => route("/customers"))}>
              Delete…
            </Button>
            <Button icon="pencil" onClick={() => setEdited(customer)}>
              Edit
            </Button>
          </>
        )}
      >
        {(customer) => (
          <Details
            items={[
              { label: "Email", value: <Link email={customer.email} /> },
              { label: "Notes", value: customer.notes },
              { label: "Added", value: <Time value={customer.createdAt} /> },
            ]}
          />
        )}
      </DetailPage>
      {edited && <CustomerForm customer={edited} onClose={() => setEdited(undefined)} />}
    </>
  );
}
