import { deleteCustomerMutation, listCustomersInfiniteQueryKey } from "../../api/@tanstack/preact-query.gen";
import { useDelete } from "../../layouts/useDelete";

/** One place for the list and the page of a customer, so that both ask the same question. */
export const useDeleteCustomer = () => useDelete({ noun: "customer", mutation: deleteCustomerMutation(), lists: listCustomersInfiniteQueryKey() });
