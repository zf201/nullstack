import { CustomerDetails } from "../features/customers/CustomerDetails";

export function CustomerPage({ id }: { id: string }) {
  return <CustomerDetails id={id} />;
}
