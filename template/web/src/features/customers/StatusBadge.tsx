import type { Customer } from "../../api";
import { Badge, type Tone } from "../../ui/Badge";
import type { Option } from "../../ui/Select";

export const statusOptions: readonly Option<Customer["status"]>[] = [
  { value: "lead", label: "Lead" },
  { value: "active", label: "Active" },
  { value: "former", label: "Former" },
];

const tones: Record<Customer["status"], Tone> = { lead: "accent", active: "success", former: "neutral" };

export function StatusBadge({ status }: { status: Customer["status"] }) {
  return <Badge tone={tones[status]}>{statusOptions.find(({ value }) => value === status)?.label ?? status}</Badge>;
}
