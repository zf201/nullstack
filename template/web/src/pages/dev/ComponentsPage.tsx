import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { Problem } from "../../api";
import { FormDialog } from "../../layouts/FormDialog";
import { PageHead } from "../../layouts/PageHead";
import { cx } from "../../lib/cx";
import { today } from "../../lib/dates";
import { useForm } from "../../lib/form";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { CodeInput } from "../../ui/CodeInput";
import { confirm } from "../../ui/Confirm";
import { Details } from "../../ui/Details";
import { Dialog } from "../../ui/Dialog";
import { EmptyState } from "../../ui/EmptyState";
import { Field } from "../../ui/Field";
import { Icon } from "../../ui/Icon";
import { type IconName, icons } from "../../ui/icons";
import { FileInput } from "../../ui/FileInput";
import { Input } from "../../ui/Input";
import { Kbd } from "../../ui/Kbd";
import { Link } from "../../ui/Link";
import { Menu } from "../../ui/Menu";
import { Notice } from "../../ui/Notice";
import { SearchPicker } from "../../ui/SearchPicker";
import { Select } from "../../ui/Select";
import { Skeleton } from "../../ui/Skeleton";
import { Table } from "../../ui/Table";
import { Textarea } from "../../ui/Textarea";
import { Time } from "../../ui/Time";
import { toast } from "../../ui/Toast";
import { type Order, OrderForm } from "./OrderForm";

/** Every component in every state, at /dev/ui. The build leaves this page out. A new component gets a section here. */
export function ComponentsPage() {
  return (
    <>
      <PageHead title="Components" note="ui/ · every state" />
      <div class="mt-5 grid grid-cols-[repeat(auto-fit,minmax(min(300px,100%),1fr))] gap-x-8 gap-y-6">
        <Buttons />
        <Inputs />
        <Codes />
        <Choices />
        <Pickers />
        <Section title="Badge · Kbd · Time · Link">
          <Row>
            <Badge>Draft</Badge>
            <Badge tone="accent">New</Badge>
            <Badge tone="success" dot>
              Paid
            </Badge>
            <Badge tone="warning" dot>
              Due soon
            </Badge>
            <Badge tone="danger" dot>
              Overdue
            </Badge>
          </Row>
          <Row>
            <Kbd keys="mod+k" /> go to <Kbd keys="/" /> search <Kbd keys="n" /> new
          </Row>
          <Row>
            <Time value={new Date().toISOString()} /> · <Time value="2026-01-31" /> · <Time value={null} />
          </Row>
          <Row>
            <Link href="https://example.com" /> · <Link email="ana@example.com" />
          </Row>
        </Section>
        <Section title="Notice">
          <Notice tone="danger" title="Orders could not be loaded" action={{ label: "Try again", icon: "rotate-cw", onClick: () => {} }}>
            Something went wrong on the server.
          </Notice>
          <Notice tone="warning">3 invoices are due this week.</Notice>
          <Notice>Showing the last loaded copy.</Notice>
        </Section>
        <Overlays />
        <Section title="Skeleton · EmptyState">
          <Skeleton class="w-3/5" />
          <Skeleton class="w-4/5" />
          <Skeleton class="w-2/5" />
          <EmptyState icon="package" title="No orders yet" text="Orders you make show up here." action={<Button icon="plus">New order</Button>} />
        </Section>
        <Section title="Details">
          <Details
            items={[
              { label: "Email", value: "orders@harborprint.example" },
              { label: "Phone", value: "" },
              { label: "Notes", value: "Prefers delivery before noon.\nRing twice." },
            ]}
          />
        </Section>
        <Tables />
        <Section title="Icon" wide>
          <div class="grid grid-cols-[repeat(auto-fill,minmax(150px,1fr))] gap-2">
            {(Object.keys(icons) as IconName[]).map((name) => (
              <span key={name} class="flex items-center gap-2 text-xs text-ink-2">
                <Icon name={name} class="text-ink" /> {name}
              </span>
            ))}
          </div>
        </Section>
        <Section title="Colours" wide>
          <div class="grid grid-cols-[repeat(auto-fill,minmax(112px,1fr))] gap-2">
            {swatches.map((swatch) => (
              <div key={swatch} class="overflow-hidden rounded-md border border-line">
                <div class={cx("h-8", swatch)} />
                <p class="px-1.5 py-1 font-mono text-2xs text-ink-2">{swatch.slice(3)}</p>
              </div>
            ))}
          </div>
        </Section>
      </div>
    </>
  );
}

const swatches = [
  ...["bg-page", "bg-panel", "bg-raised", "bg-field", "bg-control", "bg-hover", "bg-pressed", "bg-line", "bg-line-strong", "bg-ink", "bg-ink-2", "bg-ink-3"],
  ...["bg-accent", "bg-on-accent", "bg-accent-soft", "bg-danger", "bg-on-danger", "bg-danger-ink", "bg-danger-soft"],
  ...["bg-success-ink", "bg-success-soft", "bg-warning-ink", "bg-warning-soft"],
];

const focused = "outline-2 outline-offset-2 outline-accent"; // as with the keyboard

function Buttons() {
  return (
    <Section title="Button">
      <Row>
        <Button variant="primary" icon="plus">
          Primary
        </Button>
        <Button>Secondary</Button>
        <Button variant="ghost">Ghost</Button>
        <Button variant="danger">Delete</Button>
      </Row>
      <Row>
        <Button variant="primary" size="sm">
          Small
        </Button>
        <Button size="sm">Small</Button>
        <Button variant="ghost" size="sm" icon="ellipsis" label="More" />
        <Button icon="plus" label="Add" />
        <Button href="/dev/ui">Link</Button>
      </Row>
      <Row>
        <Button variant="primary" busy>
          Saving…
        </Button>
        <Button disabled>Disabled</Button>
        <Button class={focused}>Focused</Button>
      </Row>
    </Section>
  );
}

function Codes() {
  const [code, setCode] = useState("");
  const [wrong, setWrong] = useState("K7QM-4XRP");
  return (
    <Section title="CodeInput">
      <Field label="Code" hint="We sent it to ana@example.com.">
        <CodeInput name="code" value={code} onValue={setCode} />
      </Field>
      <Field label="Code" error="is not the one from the newest mail; you have 4 more tries">
        <CodeInput name="wrong" value={wrong} onValue={setWrong} />
      </Field>
    </Section>
  );
}

function Inputs() {
  const [name, setName] = useState("Harbor Print Studio");
  const [email, setEmail] = useState("");
  const [wrong, setWrong] = useState("orders@harborprint");
  const [search, setSearch] = useState("harbor");
  const [day, setDay] = useState(today);
  const [password, setPassword] = useState("secret");
  const [file, setFile] = useState<File | null>(null);
  return (
    <Section title="Field · Input">
      <Field label="Name">
        <Input value={name} onValue={setName} />
      </Field>
      <Field label="Email" optional hint="Invoices are sent here.">
        <Input type="email" placeholder="name@example.com" value={email} onValue={setEmail} />
      </Field>
      <Field label="Email" error="is not an email address">
        <Input value={wrong} onValue={setWrong} />
      </Field>
      <Field label="Reference">
        <Input value="LS-2026-0042" onValue={() => {}} disabled />
      </Field>
      <Field label="Due">
        <Input type="date" value={day} onValue={setDay} />
      </Field>
      <Field label="Password">
        <Input type="password" autocomplete="current-password" value={password} onValue={setPassword} />
      </Field>
      <Field label="Contract" optional>
        <FileInput value={file} onValue={setFile} accept=".pdf" />
      </Field>
      <Input type="search" icon="search" aria-label="Search" value={search} onValue={setSearch} end={<Kbd keys="/" />} />
    </Section>
  );
}

const countries = [
  { value: "si", label: "Slovenia" },
  { value: "at", label: "Austria" },
] as const;

function Choices() {
  const [country, setCountry] = useState<"si" | "at">("si");
  const [copy, setCopy] = useState(true);
  const [paid, setPaid] = useState(false);
  const [note, setNote] = useState("Prefers delivery before noon.");
  return (
    <Section title="Select · Checkbox · Textarea">
      <Field label="Country">
        <Select value={country} onValue={setCountry} options={countries} />
      </Field>
      <Checkbox label="Send a copy to me" hint="At the address of your account." value={copy} onValue={setCopy} />
      <Checkbox label="Mark as paid" value={paid} onValue={setPaid} />
      <Checkbox label="Terms" error="must be accepted" value={false} onValue={() => {}} />
      <Checkbox label="Not now" value disabled onValue={() => {}} />
      <Field label="Note" optional>
        <Textarea value={note} onValue={setNote} rows={2} />
      </Field>
    </Section>
  );
}

const people = [
  { id: "1", name: "Harbor Print Studio", email: "orders@harborprint.example" },
  { id: "2", name: "Žiga Hribar", email: "ziga.hribar@example.com" },
  { id: "3", name: "Alpine Bakery d.o.o.", email: "hello@alpinebakery.example" },
];
type Person = (typeof people)[number];

const wait = (milliseconds: number) => new Promise((resolve) => setTimeout(resolve, milliseconds));

async function findPeople(text: string): Promise<Person[]> {
  await wait(300);
  return people.filter(({ name }) => name.toLowerCase().includes(text.toLowerCase()));
}

function Pickers() {
  const [person, setPerson] = useState<Person | null>(people[0] ?? null);
  const common = { value: person, onValue: setPerson, itemLabel: ({ name }: Person) => name, itemHint: ({ email }: Person) => email };
  return (
    <Section title="SearchPicker">
      <Field label="Customer" hint="Type zzz to find nothing.">
        <SearchPicker {...common} search={findPeople} />
      </Field>
      <Field label="Always searching">
        <SearchPicker {...common} value={null} search={() => new Promise<Person[]>(() => {})} />
      </Field>
      <Field label="Always failing" error="must not be blank">
        <SearchPicker {...common} value={null} search={() => Promise.reject(new Error("no connection"))} />
      </Field>
      <Field label="Disabled">
        <SearchPicker {...common} search={findPeople} disabled />
      </Field>
    </Section>
  );
}

function Overlays() {
  const [open, setOpen] = useState<"dialog" | "form" | "order" | null>(null);
  const close = () => setOpen(null);
  const [order, setOrder] = useState<Order>();
  return (
    <Section title="Dialog · confirm · Menu · toast">
      <Row>
        <Button onClick={() => setOpen("dialog")}>Dialog</Button>
        <Button onClick={() => setOpen("form")}>Form that fails</Button>
        <Button onClick={() => setOpen("order")}>{order ? "Form, edit" : "Form"}</Button>
        <Button
          onClick={() => {
            void confirm({ title: "Delete Harbor Print Studio?", text: "This cannot be undone.", confirmLabel: "Delete customer", danger: true }).then((yes) =>
              toast(yes ? "Deleted" : "Kept"),
            );
          }}
        >
          confirm
        </Button>
        <Menu
          label="Example"
          align="start"
          items={[
            { heading: "A heading" },
            { label: "Open", icon: "eye", onSelect: () => toast("Open") },
            { label: "Not possible", icon: "copy", disabled: true },
            { separator: true },
            { label: "Delete…", icon: "trash-2", danger: true, onSelect: () => toast("Delete") },
          ]}
        >
          {(trigger) => <Button {...trigger}>Menu</Button>}
        </Menu>
      </Row>
      <Row>
        <Button onClick={() => toast("Harbor Print Studio was added", { action: { label: "Open", run: () => {} } })}>toast</Button>
        <Button onClick={() => toast("Ana Novak could not be deleted. Nothing was changed.", { tone: "error" })}>toast, error</Button>
      </Row>
      {open === "dialog" && (
        <Dialog size="lg" title="A dialog" description="It has room for more." onClose={close} footer={(done) => <Button onClick={done}>Done</Button>}>
          {Array.from({ length: 30 }, (_, i) => (
            <p key={i}>A long text scrolls between the title and the buttons.</p>
          ))}
        </Dialog>
      )}
      {open === "form" && <FailingForm onClose={close} />}
      {open === "order" && (
        <OrderForm
          order={order}
          onClose={close}
          save={async (edit) => {
            await wait(300);
            const saved = { ...edit, id: "1", customerName: order?.customerName ?? "a new customer" };
            setOrder(saved);
            return saved;
          }}
        />
      )}
    </Section>
  );
}

const refused: Problem = {
  status: 422,
  code: "invalid",
  title: "Validation failed",
  errors: [
    { field: "name", message: "must not be blank" },
    { field: "", message: "try again later" },
  ],
};

function FailingForm({ onClose }: { onClose: () => void }) {
  const form = useForm({
    initial: { name: "" },
    save: async () => {
      await wait(800);
      throw refused; // eslint-disable-line @typescript-eslint/only-throw-error -- as the API client does
    },
    onSaved: onClose,
  });
  return (
    <FormDialog title="New order" submitLabel="Add order" form={form} onClose={onClose}>
      <Field label="Name" error={form.errors.name}>
        <Input {...form.field("name")} />
      </Field>
    </FormDialog>
  );
}

function Tables() {
  const columns = [
    { header: "Name", cell: ({ name }: Person) => name },
    { header: "Email", cell: ({ email }: Person) => email, muted: true, hideBelow: "sm" as const },
    { header: "Orders", cell: ({ id }: Person) => Number(id) * 7, align: "end" as const, hideBelow: "sm" as const, width: "w-24" },
  ];
  return (
    <Section title="Table: rows, busy, loading" wide>
      <Table
        label="Customers"
        rows={people}
        columns={columns}
        secondary={({ email }) => [<Badge tone="accent">New</Badge>, email]}
        rowHref={() => "/dev/ui"}
        rowName={({ name }) => name}
        rowActions={() => [{ label: "Edit", icon: "pencil", onSelect: () => toast("Edit") }]}
      />
      <Table label="Customers of the search before" rows={people.slice(0, 1)} columns={columns} busy />
      <Table<Person> label="Customers that load" rows={undefined} columns={columns} />
    </Section>
  );
}

function Section({ title, wide, children }: { title: string; wide?: boolean; children: ComponentChildren }) {
  return (
    <section class={cx("grid min-w-0 content-start gap-3", wide && "col-span-full")}>
      <h2 class="border-b border-line pb-1.5 text-2xs font-medium tracking-[0.04em] text-ink-2 uppercase">{title}</h2>
      {children}
    </section>
  );
}

const Row = ({ children }: { children: ComponentChildren }) => <div class="flex flex-wrap items-center gap-2">{children}</div>;
