import { CustomerList } from "../features/customers/CustomerList";

/** A page is what a Route of App.tsx shows. It only puts features together: the work is in them. */
export function CustomersPage() {
  return <CustomerList />;
}
