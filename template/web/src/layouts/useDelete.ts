import { type MutationOptions, type QueryKey, useMutation, useQueryClient } from "@tanstack/preact-query";
import { removeRow } from "../lib/list";
import { messageFor } from "../lib/problem";
import { texts } from "../lib/texts";
import { confirm } from "../ui/Confirm";
import { toast } from "../ui/Toast";

type Options<Answer, Failure, Context> = {
  /** Within a sentence: "customer". */
  noun: string;
  mutation: MutationOptions<Answer, Failure, { path: { id: string } }, Context>;
  /** The key of the lists that have the record. */
  lists: QueryKey;
};

/**
 * Deletes a record after a question. In a list, the row goes at once, and comes back
 * if the server refuses. On the page of the record, pass where to go once it is
 * deleted.
 *
 * @example
 * const { remove } = useDelete({ noun: "order", mutation: deleteOrderMutation(), lists: listOrdersInfiniteQueryKey() });
 * remove({ id: order.id, name: order.number });
 * remove({ id: order.id, name: order.number }, () => route("/orders"));
 */
export function useDelete<Answer, Failure, Context>({ noun, mutation, lists }: Options<Answer, Failure, Context>) {
  const queryClient = useQueryClient();
  const { mutateAsync, isPending } = useMutation(mutation);

  const run = async ({ id, name }: { id: string; name: string }, onDeleted?: () => void) => {
    const { title, text, confirm: confirmLabel, done, failed } = texts.delete;
    if (!(await confirm({ title: title(name), text, confirmLabel: confirmLabel(noun), danger: true }))) return;
    const putBack = onDeleted ? undefined : await removeRow(queryClient, lists, id);
    try {
      await mutateAsync({ path: { id } });
      if (onDeleted) await removeRow(queryClient, lists, id); // or the list would show it for a moment
      toast(done(name));
      onDeleted?.();
    } catch (error) {
      putBack?.();
      toast(`${failed(name)} ${messageFor(error)}`, { tone: "error" });
    }
    void queryClient.invalidateQueries({ queryKey: lists });
  };

  return { remove: (record: { id: string; name: string }, onDeleted?: () => void) => void run(record, onDeleted), isDeleting: isPending };
}
