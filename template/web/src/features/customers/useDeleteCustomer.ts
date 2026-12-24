import { useMutation, useQueryClient } from "@tanstack/preact-query";
import type { Customer } from "../../api";
import { deleteCustomerMutation, getCustomerQueryKey, listCustomersInfiniteQueryKey } from "../../api/@tanstack/preact-query.gen";
import { removeRow } from "../../lib/list";
import { messageFor } from "../../lib/problem";
import { confirm } from "../../ui/Confirm";
import { toast } from "../../ui/Toast";

/**
 * Deletes a customer after a question. The customer leaves the list at once, and
 * comes back if the server refuses. onConfirmed runs after the answer yes.
 */
export function useDeleteCustomer() {
  const queryClient = useQueryClient();
  const { mutateAsync } = useMutation(deleteCustomerMutation());
  const lists = listCustomersInfiniteQueryKey();

  return async ({ id, name }: Customer, onConfirmed?: () => void) => {
    const isSure = await confirm({ title: `Delete ${name}?`, text: "This cannot be undone.", confirmLabel: "Delete customer", danger: true });
    if (!isSure) return;
    onConfirmed?.();
    const putBack = await removeRow(queryClient, lists, id);
    try {
      await mutateAsync({ path: { id } });
      queryClient.removeQueries({ queryKey: getCustomerQueryKey({ path: { id } }) });
      toast(`${name} was deleted`);
    } catch (error) {
      putBack();
      toast(`${name} could not be deleted. ${messageFor(error)}`, { tone: "error" });
    }
    void queryClient.invalidateQueries({ queryKey: lists });
  };
}
