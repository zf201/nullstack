import { deleteCustomerMutation, listCustomersInfiniteQueryKey } from "../../api/@tanstack/preact-query.gen";
import { useDelete } from "../../layouts/useDelete";

export const useDeleteCustomer = () => useDelete({ noun: "customer", mutation: deleteCustomerMutation(), lists: listCustomersInfiniteQueryKey() });
