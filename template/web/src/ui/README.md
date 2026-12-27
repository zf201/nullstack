<!-- Generated from the comments in the code by ui-readme.ts. DO NOT EDIT. Change the comment, then run: null gen -->

# What an interface is made of

Look here before you write interface code. Everything is shown in every state at /dev/ui while the app runs with `null dev`.

## How to make a page

`null make module` writes all of this for a new module, in `src/features/<name>`. By hand, start from the files of a module that has them:

1. A list: `<Type>List.tsx`. `ListPage` shows it in every state; the operation answers `{ items, next }`.
2. One record: `<Type>Details.tsx`, and `useDelete<Type>.ts` for deleting.
3. Return it from a page in `src/pages`, add the page to `src/App.tsx`, and to `src/nav.ts` if it belongs in the sidebar.

## How to make a form

This one adds and changes an order. In a feature, `save` is the `mutateAsync` of a mutation: the `<Type>Form.tsx` of a module shows that, what to refresh, and `reload` for when two people change the same record.

```tsx
import { listCustomers } from "../../api";
import { FormDialog } from "../../layouts/FormDialog";
import { today } from "../../lib/dates";
import { useForm } from "../../lib/form";
import { parseWhole } from "../../lib/number";
import { Field } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { SearchPicker } from "../../ui/SearchPicker";
import { toast } from "../../ui/Toast";

// In a feature, these two are types from src/api.
export type Order = { id: string; customerId: string; customerName: string; dueOn: string; quantity: number };
export type OrderEdit = Pick<Order, "customerId" | "dueOn" | "quantity">;

/** What the controls hold. The names are those of the API, so that its errors find their fields. */
type Values = { customerId: { id: string; name: string } | null; dueOn: string; quantity: string };

const blank = (): Values => ({ customerId: null, dueOn: today(), quantity: "" });
const editOf = ({ customerId, customerName, dueOn, quantity }: Order): Values => ({
  customerId: { id: customerId, name: customerName },
  dueOn,
  quantity: String(quantity),
});

async function searchCustomers(search: string, signal: AbortSignal) {
  const { data } = await listCustomers({ query: search ? { search } : {}, signal, throwOnError: true });
  return data.items;
}

type OrderFormProps = { order?: Order | undefined; save: (order: OrderEdit) => Promise<Order>; onClose: () => void };

/** Adds an order, or changes the given one. */
export function OrderForm({ order, save, onClose }: OrderFormProps) {
  const form = useForm({
    initial: order ? editOf(order) : blank(),
    // The form has refused an empty customer by now.
    save: ({ customerId, dueOn, quantity }) => save({ customerId: customerId?.id ?? "", dueOn, quantity: parseWhole("quantity", quantity) }),
    onSaved: (saved) => {
      onClose();
      toast(`The order of ${saved.customerName} was saved`);
    },
  });

  return (
    <FormDialog title={order ? "Edit order" : "New order"} submitLabel={order ? "Save changes" : "Add order"} form={form} onClose={onClose}>
      <Field label="Customer" error={form.errors.customerId}>
        <SearchPicker {...form.field("customerId")} search={searchCustomers} itemLabel={({ name }) => name} itemHint={({ email }) => email} />
      </Field>
      <Field label="Due" error={form.errors.dueOn}>
        <Input {...form.field("dueOn")} type="date" />
      </Field>
      <Field label="Quantity" error={form.errors.quantity}>
        <Input {...form.field("quantity")} inputMode="numeric" />
      </Field>
    </FormDialog>
  );
}
```

- **Names:** each value has the name that the API gives it, and a `Field`. Then its errors appear there. Everything else appears at the top of the form.
- **A record:** `SearchPicker`. The value is the record, or its ID and name; send the ID.
- **A day:** `type="date"`. The value is text such as 2026-12-24, as in the API. If it is optional, send `dueOn || null`, or what the API wants for none.
- **A number:** `inputMode="numeric"`. The value is text: send `parseWhole("quantity", quantity)`, and for an optional one `quantity.trim() === "" ? null : parseWhole("quantity", quantity)`. It refuses what is empty or no whole number, at the field. **Money:** `inputMode="decimal"`, `parseMoney` and `moneyText`. Not `type="number"`: some browsers read "12,50" as 1250.
- **A file:** `FileInput`. **A few fixed values:** `Select`. **Yes or no:** `Checkbox`.
- **Addresses from data:** `Link`, never `<a href={…}>`: only http, https and mailto are safe.

## Pages and dialogs

### AppShell

`src/layouts/AppShell`: The frame of every page: the sidebar with the navigation of src/nav.ts, which on a phone comes in from the left, the theme, "Go to", toasts and confirm. App.tsx has it already, so a page only returns its content.

```tsx
<AppShell nav={nav} user={user} onSignOut={signOut}><Router>…</Router></AppShell>
```

### AuthPage

`src/layouts/AuthPage`: A page for people who are not signed in: one narrow column with the name of the app, and without its navigation.

```tsx
<AuthPage title="Sign in" footer={<a href="/sign-up">Create an account</a>}>
  <form {...form.props}>…</form>
</AuthPage>
```

### DetailPage

`src/layouts/DetailPage`: A page about one record: a way back to the list, its name, its actions, and what you put in. It takes care of loading, errors and a record that does not exist.

```tsx
const query = useQuery(getOrderOptions({ path: { id } }));
return (
  <DetailPage back={{ href: "/orders", label: "Orders" }} query={query} title={(order) => order.number}>
    {(order) => <Details items={[{ label: "Total", value: order.total }]} />}
  </DetailPage>
);
```

### FormDialog

`src/layouts/FormDialog`: A form of up to about five fields in a dialog, for adding and changing a record. It asks before unsaved text is lost, and stays open while it saves. Take it off the page in onClose, and in onSaved of the form.

```tsx
<FormDialog title="New order" submitLabel="Add order" form={form} onClose={onClose}>
  <Field label="Number" error={form.errors.number}>
    <Input {...form.field("number")} />
  </Field>
</FormDialog>
```

### GoTo

`src/layouts/GoTo`: Finds a page or an action by its name, on ⌘K. It lists the pages of src/nav.ts and every Button on the page that has a shortcut. AppShell opens it.

```tsx
{isOpen && <GoTo nav={nav} onClose={() => setIsOpen(false)} />}
```

### ListPage

`src/layouts/ListPage`: A page with a list: title, search, filters and a Table. It decides what is shown while the list loads, when it failed, is empty, or when nothing matches.

```tsx
const filters = useFilters("search");
const list = useList(listOrdersInfiniteOptions({ query: { search: filters.values.search } }));
return (
  <ListPage title="Orders" noun="orders" list={list} filters={filters} action={newButton}
    empty={{ icon: "package", title: "No orders yet" }}
    columns={[{ header: "Number", cell: (order) => order.number }]} />
);
```

### LoadError

`src/layouts/LoadError`: Takes the place of what could not be loaded. ListPage and DetailPage have it.

```tsx
if (query.isError) return <LoadError what="The report" error={query.error} isLoading={query.isFetching} onTryAgain={() => void query.refetch()} />;
```

### PageHead

`src/layouts/PageHead`: The title of a page, also in the browser tab, with its actions at the right. ListPage and DetailPage have one; use it for a page of another shape.

```tsx
<PageHead title="Settings" actions={<Button variant="primary">Save</Button>} />
```

### PageSection

`src/layouts/PageSection`: A part of a page with its own title. With aside, narrow things such as a form fill the width that all pages have.

```tsx
<PageSection title="Outages">{table}</PageSection>
<PageSection aside title="Your details" text="Others see your name.">{form}</PageSection>
```

### useDelete

`src/layouts/useDelete`: Deletes a record after a question. In a list, the row goes at once, and comes back if the server refuses. On the page of the record, pass where to go once it is deleted.

```tsx
const { remove } = useDelete({ noun: "order", mutation: deleteOrderMutation(), lists: listOrdersInfiniteQueryKey() });
remove({ id: order.id, name: order.number });
remove({ id: order.id, name: order.number }, () => route("/orders"));
```

## Components

### Badge

`src/ui/Badge`: A short status of a record. The text says it, because not everybody sees the colour.

```tsx
<Badge tone="success" dot>Paid</Badge>
```

### Button

`src/ui/Button`: Everything that is clicked: actions, and links that should look like one. With busy or disabled it keeps the keyboard focus, which the attribute disabled loses.

```tsx
<Button variant="primary" icon="plus" shortcut="n" onClick={add}>New customer</Button>
<Button variant="ghost" icon="x" label="Close" onClick={close} />
```

### Checkbox

`src/ui/Checkbox`: Yes or no. It has its own label and error, so it needs no Field.

```tsx
<Checkbox label="Send a copy to me" error={form.errors.copy} {...form.field("copy")} />
```

### CodeInput

`src/ui/CodeInput`: The code from a mail, in one field that takes it in any form, also the whole mail. It sends its form by itself once the code is complete.

```tsx
<Field label="Code" error={form.errors.code}>
  <CodeInput {...form.field("code")} />
</Field>
```

### Details

`src/ui/Details`: The values of one record, each with its name. An empty value is shown as "–".

```tsx
<Details items={[{ label: "Email", value: customer.email }, { label: "Added", value: <Time value={customer.createdAt} /> }]} />
```

### Dialog

`src/ui/Dialog`: A window above the page, on a phone a sheet from the bottom. It is open while it is on the page, so it always starts fresh. For a form use FormDialog, and for a question confirm.

```tsx
{isOpen && (
  <Dialog title="Share" onClose={() => setIsOpen(false)} footer={(close) => <Button onClick={close}>Done</Button>}>
    <p>Everybody with the link can see this.</p>
  </Dialog>
)}
```

### EmptyState

`src/ui/EmptyState`: Takes the place of something that is not there, and says what to do about it. ListPage shows it by itself.

```tsx
<EmptyState icon="users" title="No customers yet" text="Customers you add show up here." action={newButton} />
```

### Field

`src/ui/Field`: A label with one control inside: Input, Textarea, Select or SearchPicker. Shows the hint or the error below and connects all of them for screen readers.

```tsx
<Field label="Name" error={form.errors.name}>
  <Input {...form.field("name")} maxLength={200} />
</Field>
```

### FileInput

`src/ui/FileInput`: Chooses one file.

```tsx
<Field label="Contract" error={form.errors.contract}>
  <FileInput {...form.field("contract")} accept=".pdf" />
</Field>
```

### Icon

`src/ui/Icon`: A small picture from src/ui/icons.tsx, which says how to add one. Screen readers skip it, so the meaning has to be in a text next to it or in a label.

```tsx
<Icon name="users" class="text-ink-2" />
```

### Input

`src/ui/Input`: One line of text, and with type also a date, a number, an email address or a search, which gets a button that clears it. Give it a Field, or an aria-label.

```tsx
<Input type="email" value={email} onValue={setEmail} />
<Input type="date" min={today()} value={dueOn} onValue={setDueOn} />
```

### Kbd

`src/ui/Kbd`: Shows the keys of a shortcut: "n", "/", "mod+k". Hidden on touch screens.

```tsx
<Kbd keys="mod+k" />
```

### Link

`src/ui/Link`: A link to an address from data, such as the website of a customer, or to an email address. Without a safe address it is only text. For a page of the app use <a>.

```tsx
<Link href={customer.website} />
<Link email={customer.email} />
```

### Logo

`src/ui/Logo`: The mark of the app, at the top of the sidebar and of the sign-in. Until a project has its own it is the first letter of the name. Replace what is inside the <svg>, here and in public/icon.svg. A mask or gradient needs an ID from useId, because the mark can be on a page twice.

```tsx
<Logo class="size-6 text-accent" />
```

### Menu

`src/ui/Menu`: Actions behind a button. End the label of an action with "…" if a question or a form follows, and put a dangerous one last.

```tsx
<Menu label="Order" items={[{ label: "Edit", icon: "pencil", onSelect: edit }, { separator: true }, { label: "Delete…", icon: "trash-2", danger: true, onSelect: remove }]}>
  {(trigger) => <Button {...trigger} variant="ghost" icon="ellipsis" label="Actions" />}
</Menu>
```

### Modal

`src/ui/Modal`: How everything behaves that opens above the page: the page behind it is out of reach, Escape and a click outside close it, and the focus goes back to where it was. It is open while it is on the page. Use Dialog, unless you need another shape.

```tsx
{isOpen && <Modal label="Preview" onClose={() => setIsOpen(false)}>{(close) => <Button onClick={close}>Close</Button>}</Modal>}
```

### Notice

`src/ui/Notice`: A message that stays where it matters: above a form, or in place of what could not be loaded. For "it worked" use toast.

```tsx
<Notice tone="danger" title="The orders could not be loaded" action={{ label: "Try again", onClick: retry }}>
  {messageFor(error)}
</Notice>
```

### SearchInput

`src/ui/SearchInput`: Searches while somebody types. The key "/" leads to it. ListPage has one already.

```tsx
<SearchInput value={search} onSearch={setSearch} placeholder="Search orders" />
```

### SearchPicker

`src/ui/SearchPicker`: Chooses one record among many, such as the customer of an order. It searches in the API while somebody types.

```tsx
<Field label="Customer" error={form.errors.customer}>
  <SearchPicker {...form.field("customer")} search={searchCustomers} itemLabel={(c) => c.name} itemHint={(c) => c.email} />
</Field>
```

### Select

`src/ui/Select`: A choice of a few fixed values, with the list of the browser. For records from the API use SearchPicker.

```tsx
<Select value={status} onValue={setStatus} options={[{ value: "open", label: "Open" }, { value: "done", label: "Done" }]} />
```

### Skeleton

`src/ui/Skeleton`: Stands for a text that is still loading. Give it the width of the text. What waits around it has aria-busy and a label, as Table does by itself.

```tsx
<Skeleton class="w-40" />
```

### Table

`src/ui/Table`: Records in rows. A click anywhere in a row opens it, "⋯" holds its actions, and on a phone there is room for the first column, with secondary below it: give all others hideBelow: "sm". For a page with a list use ListPage, which has a Table.

```tsx
<Table
  label="Orders"
  rows={orders}
  rowHref={(order) => `/orders/${order.id}`}
  columns={[
    { header: "Number", cell: (order) => order.number },
    { header: "Total", cell: (order) => formatMoney(order.total), align: "end", hideBelow: "sm", width: "w-30" },
  ]}
  secondary={(order) => [formatMoney(order.total)]}
/>
```

### Textarea

`src/ui/Textarea`: Text of several lines. The reader can make it higher.

```tsx
<Field label="Notes" optional error={form.errors.notes}>
  <Textarea {...form.field("notes")} />
</Field>
```

### Time

`src/ui/Time`: Shows when something happened, short and in the reader's time zone. The full time is its tooltip. A value without a time, such as a due date, is shown as that day, and no value as "–".

```tsx
<Time value={customer.createdAt} />
```

### confirm

`src/ui/Confirm`: Asks before something that cannot be undone. The focus starts on Cancel.

```tsx
if (await confirm({ title: `Delete ${order.number}?`, text: "This cannot be undone.", confirmLabel: "Delete order", danger: true })) remove();
```

### toast

`src/ui/Toast`: Says at the bottom of the screen that something worked, or that something failed which the reader no longer looks at. An error stays until it is dismissed or the next page opens. Inside a dialog use Notice.

```tsx
toast("Ana Novak was added", { action: { label: "Open", run: () => route(`/customers/${id}`) } });
toast(messageFor(error), { tone: "error" });
```

## Hooks and helpers

### goToSite

`src/lib/leave`: Goes to another site, such as a payment or a sign-in, also right after a form was saved, where location.href can fail. Takes only complete http and https addresses.

```tsx
onSaved: (order) => goToSite(order.paymentUrl),
```

### useFilters

`src/lib/filters`: Keeps the search and the filters of a list in the address, so that reload, Back and a copied link show the same list.

```tsx
const filters = useFilters("search", "status");
const list = useList(listOrdersInfiniteOptions({ query: { search: filters.values.search } }));
```

### useForm

`src/lib/form`: Connects a form with the API: it holds the values, sends them once however often somebody clicks, puts the server's errors at their fields, moves the focus to the first of them, and warns before the page is left with unsaved text. With reload, it can take over what somebody else has changed meanwhile.

```tsx
const form = useForm({
  initial: { name: "" },
  save: (values) => create.mutateAsync({ body: values }),
  onSaved: (customer) => toast(`${customer.name} was added`),
});
```

### useList

`src/lib/list`: Loads a list of the API page by page, for ListPage.

```tsx
const list = useList(listCustomersInfiniteOptions({ query: { search } }));
const list = useList(listOrdersInfiniteOptions(), { refreshEvery: 30_000 }); // what changes by itself
```

## Icons

arrow-left, blocks, check, chevron-down, chevrons-up-down, circle-check, copy, ellipsis, eye, info, loader-circle, log-out, menu, monitor, moon, package, panel-left, pencil, plus, rotate-cw, search, settings, sun, user, users, x, circle-alert, trash-2, triangle-alert. To add one, see the comment in src/ui/icons.tsx.
