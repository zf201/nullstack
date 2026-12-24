<!-- Generated from the comments in the code by ui-readme.ts. DO NOT EDIT. Change the comment, then run: npm run gen:ui -->

# What an interface is made of

Look here before you write interface code. Everything is shown in every state at /dev/ui while the app runs with `null dev`. How it fits together, and how to make a page and a form: docs/frontend.md.

## Pages and dialogs

### AppShell

`src/layouts/AppShell`: The frame of every page: the sidebar with the navigation of src/nav.ts, which on a phone comes in from the left, the theme, "Go to", toasts and confirm. App.tsx has it already, so a page only returns its content.

```tsx
<AppShell nav={nav} user={user}><Router>…</Router></AppShell>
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

### PageHead

`src/layouts/PageHead`: The title of a page, also in the browser tab, with its actions at the right. ListPage and DetailPage have one; use it for a page of another shape.

```tsx
<PageHead title="Settings" actions={<Button variant="primary">Save</Button>} />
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

`src/ui/Table`: Records in rows. A click anywhere in a row opens it, "⋯" holds its actions, and on a phone the first column and secondary remain. For a page with a list use ListPage, which has a Table.

```tsx
<Table
  label="Orders"
  rows={orders}
  rowHref={(order) => `/orders/${order.id}`}
  columns={[
    { header: "Number", cell: (order) => order.number },
    { header: "Total", cell: (order) => order.total, align: "end", width: "sm:w-30" },
  ]}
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

`src/ui/Time`: Shows when something happened, short and in the reader's time zone. The full time is its tooltip. A value without a time, such as a due date, is shown as that day.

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

### useFilters

`src/lib/filters`: Keeps the search and the filters of a list in the address, so that reload, Back and a copied link show the same list.

```tsx
const filters = useFilters("search", "status");
const list = useList(listOrdersInfiniteOptions({ query: { search: filters.values.search } }));
```

### useForm

`src/lib/form`: Connects a form with the API: it holds the values, sends them once however often somebody clicks, puts the server's errors at their fields, moves the focus to the first of them, and warns before the page is left with unsaved text. Every value in initial needs a Field, or nobody sees its error.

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
```

## Icons

arrow-left, blocks, calendar, check, chevron-down, chevrons-up-down, circle-check, copy, ellipsis, eye, file-text, folder, info, loader-circle, menu, monitor, moon, package, panel-left, pencil, plus, rotate-cw, search, settings, sun, users, x, circle-alert, trash-2, triangle-alert. To add one, see the comment in src/ui/icons.tsx.
