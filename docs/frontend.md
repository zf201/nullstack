# The web app

This page shows what the web app has ready, how to make a page and a form with it, and how to give a project its own look.

It is Preact with Tailwind CSS, without a component library: the components are files of your project. The index of all of them, with an example of each, is `web/src/ui/README.md`. Read it before you write interface code. While `null dev` runs, `/dev/ui` shows every component in every state. That page is not in the production build, and neither is the one that "/" shows during development.

## What is there

| Folder in `web/src` | What it holds |
|---|---|
| `ui/` | buttons, fields, dialogs, menus, tables, messages |
| `layouts/` | whole pages and dialogs: `ListPage`, `DetailPage`, `FormDialog`, and the frame around them, `AppShell` |
| `lib/` | `useForm`, `useList`, `useFilters`, dates, errors, and `texts.ts` with every text of `ui/` and `layouts/` |
| `features/customers/` | the example: a list, a form for new and changed customers, a detail page, deleting |
| `nav.ts` | the navigation in the sidebar |
| `styles.css` | every colour, size and duration |

These parts take care of what is easy to forget: the keyboard and screen readers, phones, both themes, and what is shown while something loads, fails or is empty.

The keys ⌘K or Ctrl+K open "Go to", which finds pages and actions. "/" leads to the search. A button gets its own key with `shortcut="n"`, and "Go to" then lists it.

## Make a page with a list

A list needs an operation that answers `{ items, next }`, as [`list-customers`](api-and-types.md) does. Say there is one for orders, and `null gen` has made its client. In `web/src/features/orders/OrderList.tsx`:

```tsx
export function OrderList() {
  const filters = useFilters("search");
  const { search } = filters.values;
  const list = useList(listOrdersInfiniteOptions({ query: search ? { search } : {} }));

  return (
    <ListPage
      title="Orders"
      noun="orders"
      list={list}
      filters={filters}
      empty={{ icon: "package", title: "No orders yet" }}
      columns={[
        { header: "Number", cell: (order) => order.number },
        { header: "Added", cell: (order) => <Time value={order.createdAt} />, muted: true, hideBelow: "sm" },
      ]}
    />
  );
}
```

`ListPage` decides what is shown while it loads, after an error, when there are no orders, and when none match. The search is in the address, so Back and a copied link work.

Then connect it:

1. Make `web/src/pages/OrdersPage.tsx`, which returns `<OrderList />`.
2. Add a line to `web/src/App.tsx`: `<Route path="/orders" component={OrdersPage} />`.
3. Add a line to `web/src/nav.ts`: `{ href: "/orders", label: "Orders", icon: "package" }`.

A phone has room for one column. Hide the others there with `hideBelow: "sm"`, and put what people choose a row by, such as its status and its day, into the line below the first column:

```tsx
secondary={(order) => [<StatusBadge status={order.status} />, order.dueOn && <Time value={order.dueOn} />]}
```

`CustomerList.tsx` also shows a filter, links to the detail page, and actions for each row.

## Make a form

`web/src/pages/dev/OrderForm.tsx` is a complete form to copy, with a record, a day and a number, for new and changed orders. The index shows it, and `/dev/ui` runs it. `web/src/features/customers/CustomerForm.tsx` shows the same with the API.

`useForm` holds the values and sends them. `FormDialog` shows the form, its buttons and what went wrong:

```tsx
export function OrderForm({ onClose }: { onClose: () => void }) {
  const queryClient = useQueryClient();
  const create = useMutation(createOrderMutation());
  const form = useForm({
    initial: { number: "" },
    save: (values) => create.mutateAsync({ body: values }),
    onSaved: (order) => {
      onClose();
      void queryClient.invalidateQueries({ queryKey: listOrdersInfiniteQueryKey() });
      toast(`Order ${order.number} was added`);
    },
  });

  return (
    <FormDialog title="New order" submitLabel="Add order" form={form} onClose={onClose}>
      <Field label="Number" error={form.errors.number}>
        <Input {...form.field("number")} maxLength={20} />
      </Field>
    </FormDialog>
  );
}
```

The server decides what is valid. Its message appears at the field with the same name, and the focus moves there. Everything else appears at the top of the form. So name each value as the API does, and give each a `Field`. A form is sent once, however often somebody clicks, and asks before it drops text that is not saved, also when somebody goes back or follows a link. For that, use links and the `route` of `useLocation`, not `location.href`. To go to another site, such as a payment, use `goToSite(address)` from `lib/leave.ts`: it also works in `onSaved`, right after the form has closed.

A request ends after 30 seconds without an answer, so that nobody waits forever. An upload has no limit in the browser, but the app waits 30 seconds for it (`RequestReadTimeout` in `settings.go`, or `BodyReadTimeout` of one operation). Give a slow operation more time with `makeReportMutation({ meta: { timeout: 120_000 } })`.

If two people change the same record, the second one gets a 409 whose code ends with `_changed`. With `reload`, the form then offers to load the newer version. It keeps what was typed, and says at the field what the other person wrote.

Show the form while it is needed: `{isAdding && <OrderForm onClose={() => setIsAdding(false)} />}`. It starts fresh each time.

- **A record from the API**, such as the customer of an order: `SearchPicker`. Its value is the record, or only its ID and name. Name it like the field of the API, and send its ID.
- **A few fixed values:** `Select`.
- **A day:** `<Input type="date" />`. Its value is text such as `2026-12-24`, as in the API. The form refuses half a date.
- **A whole number:** `<Input inputMode="numeric" />`. Its value is text. Send `parseWhole("quantity", quantity)` from `lib/number.ts`; if the `Field` is `optional`, send `quantity.trim() === "" ? null : parseWhole("quantity", quantity)`. What is no whole number, also "1.000", is an error at the field.
- **Money:** `<Input inputMode="decimal" />`, `parseMoney("total", total)` from `lib/money.ts`, and `moneyText` for an amount that is there. A comma and a point both work before the cents, so "12,50" is "12.50". "1.234" is refused, because it is 1234 to some people and about 1.23 to others.

  Do not use `type="number"` for these. Browsers read "12,50" there in their own way, and Safari in English makes it 1250.
- **A file:** `FileInput`.
- **Before deleting:** `useDelete`, as in `useDeleteCustomer.ts`. For other questions, `confirm`.

## Add a button that does something

A button outside a form, such as "Mark as paid", calls a mutation. In `InvoiceDetails.tsx`:

```tsx
const queryClient = useQueryClient();
const pay = useMutation({
  ...payInvoiceMutation(),
  onSuccess: (saved) => {
    queryClient.setQueryData(getInvoiceQueryKey({ path: { id: saved.id } }), saved);
    saveRow(queryClient, listInvoicesInfiniteQueryKey(), saved);
    toast(`${saved.subject} is paid`);
  },
  onError: (error) => toast(messageFor(error), { tone: "error" }),
});
```

```tsx
<Button icon="check" busy={pay.isPending} onClick={() => pay.mutate({ path: { id: invoice.id } })}>
  Mark as paid
</Button>
```

`setQueryData` changes the page, and `saveRow` the row in every list. If the action changes something else that is on the screen, such as a total, load it again with `queryClient.invalidateQueries`.

For a button that changes one field of a record, [Change one field](api-and-types.md#change-one-field) shows all layers, from the SQL to the button.

## Show two features on one page

One feature never imports another; the linter refuses it. The page knows both. Say the page of a customer should show what is still to be paid: let `CustomerDetails` take `children` and show them below its `Details`, and put a part of invoices there in `web/src/pages/CustomerPage.tsx`:

```tsx
export function CustomerPage({ id }: { id: string }) {
  return (
    <CustomerDetails id={id}>
      <OpenTotal customerId={id} />
    </CustomerDetails>
  );
}
```

## Show links from data

Use `Link` for an address or an email address that somebody typed. It makes a link only of http, https and mailto, because an address such as `javascript:…` would run as part of your page. In a text without a component, `safeHref` does the same.

## Change the look

The accent is three lines in `web/src/styles.css`, each with a value for the light and the dark theme:

```css
--color-accent: light-dark(#117474, #38f2f2);
--color-on-accent: light-dark(#ffffff, #052a2a);
--color-accent-soft: light-dark(#e2f4f4, #0e3236);
```

`on-accent` is the text on a filled button, and `accent-soft` the background of a badge. Change the colour in `web/public/icon.svg` too, and `Accent` and `OnAccent` in `internal/platform/mail/content.go`, from which [mails](jobs-and-mail.md#send-mail) get their look. Then run `null check`: a test computes the contrast of the colours in both themes, and names each pair that is hard to read. Another one says when the colours of the mails differ.

The name of the app is in `web/src/lib/app.ts`, `web/index.html` and `web/public/icon.svg`, which shows its first letter. A logo of your own goes into `web/src/ui/Logo.tsx` and `icon.svg`. `null new` fills them in.

Icons are in `web/src/ui/icons.tsx`. The first lines say how to add one.

## What the linter refuses

`null check` fails on these, and the message names what to use instead:

- a raw `<button>`, `<input>`, `<select>`, `<textarea>`, `<dialog>` or `<table>` outside `web/src/ui`
- a class that Tailwind does not know with your `styles.css`, such as `bg-blue-600` or `text-lg`, and a colour in brackets, such as `bg-[red]`
- `dark:`, because each colour has a value for both themes already
- `style` and `dangerouslySetInnerHTML`

If a component lacks something, extend it in `web/src/ui`, and show the new state in `web/src/pages/dev/ComponentsPage.tsx`. After changing the comment above a component, run `null gen`, which writes the index again.

## Browsers

| Browser | Oldest version |
|---|---|
| Chrome and Edge | 123 |
| Safari, also on the iPhone | 17.5 |
| Firefox | 128 |

In an older one, colours are missing, so the app cannot be used well.
