# The web app

This page shows what the web app has ready, how to make a page and a form with it, and how to give a project its own look.

It is Preact with Tailwind CSS, without a component library: the components are files of your project. The index of all of them, with an example of each, is `web/src/ui/README.md`. Read it before you write interface code. While `null dev` runs, `/dev/ui` shows every component in every state. That page is not in the production build.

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

`CustomerList.tsx` also shows a filter, links to the detail page, and actions for each row.

## Make a form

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

The server decides what is valid. Its message appears at the field with the same name, and the focus moves there. Everything else appears at the top of the form. So name each value as the API does, and give each a `Field`. A form is sent once, however often somebody clicks, and asks before it drops text that is not saved.

Show the form while it is needed: `{isAdding && <OrderForm onClose={() => setIsAdding(false)} />}`. It starts fresh each time.

- **A record from the API**, such as the customer of an order: `SearchPicker`. Its value is the whole record. Name it like the field of the API, and send its ID: `save: ({ customerId, ...values }) => create.mutateAsync({ body: { ...values, customerId: customerId?.id ?? "" } })`.
- **A few fixed values:** `Select`.
- **A day:** `<Input type="date" />`. Its value is text such as `2026-12-24`, as in the API.
- **Before deleting:** `confirm`, as in `useDeleteCustomer.ts`.

## Change the look

The accent is three lines in `web/src/styles.css`, each with a value for the light and the dark theme:

```css
--color-accent: light-dark(#117474, #38f2f2);
--color-on-accent: light-dark(#ffffff, #052a2a);
--color-accent-soft: light-dark(#e2f4f4, #0e3236);
```

`on-accent` is the text on a filled button, and `accent-soft` the background of a badge. Change the colour in `web/public/icon.svg` too. Then run `null check`: a test computes the contrast of the colours in both themes, and names each pair that is hard to read.

The name of the app is in `web/src/lib/app.ts`, `web/index.html` and `web/public/icon.svg`, which shows its first letter. `null new` fills them in.

Icons are in `web/src/ui/icons.tsx`. The first lines say how to add one.

## What the linter refuses

`null check` fails on these, and the message names what to use instead:

- a raw `<button>`, `<input>`, `<select>`, `<textarea>`, `<dialog>` or `<table>` outside `web/src/ui`
- a colour that is not in `styles.css`, such as `bg-blue-600`, and sizes that do not exist, such as `text-lg`
- `dark:`, because each colour has a value for both themes already
- `style`

If a component lacks something, extend it in `web/src/ui`, and show the new state in `web/src/pages/dev/ComponentsPage.tsx`. After changing the comment above a component, run `npm run gen:ui --prefix web`, which writes the index again.
