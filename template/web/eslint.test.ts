// @vitest-environment node
import { cp, mkdir, mkdtemp, readFile, realpath, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { ESLint } from "eslint";
import { check, getFileInfo, resolveConfig } from "prettier";
import { afterAll, beforeAll, describe, expect, test } from "vitest";

// A small app with the layout of this one, checked by the real ESLint with the
// real eslint.config.js. A line that has to be reported ends in
// "// want <rule> <part of the message>"; no other line may be.
const samples: Record<string, string> = {
  // What is allowed.
  "src/main.tsx": `import { App } from "./App";

export const root = App;
`,
  "src/App.tsx": `import { OrdersPage } from "./pages/OrdersPage";

export function App() {
  return <OrdersPage />;
}
`,
  "src/api/index.ts": `export type Order = { id: string; total: any };
`,
  "src/lib/money.ts": `import type { Order } from "../api";

export const total = (order: Order): string => String(order.id);
`,
  "src/ui/Button.tsx": `import type { ComponentChildren } from "preact";
import { total } from "../lib/money";

export function Button({ children }: { children: ComponentChildren }) {
  return <button type="button" title={total.name}>{children}</button>;
}
`,
  "src/ui/Input.tsx": `type Props = { id: string; value: string; onValue: (value: string) => void };

export function Input({ id, value, onValue }: Props) {
  return <input id={id} value={value} onInput={(event) => onValue(event.currentTarget.value)} />;
}
`,
  "src/layouts/Frame.tsx": `import type { ComponentChildren } from "preact";
import { total } from "../lib/money";
import { Button } from "../ui/Button";

export function Frame({ children }: { children: ComponentChildren }) {
  return (
    <main title={total.name}>
      <Button>{children}</Button>
    </main>
  );
}
`,
  "src/features/orders/Row.tsx": `export function Row() {
  return <li>row</li>;
}
`,
  "src/features/orders/OrderList.tsx": `import { useId, useState } from "preact/hooks";
import type { Order } from "../../api";
import { Frame } from "../../layouts/Frame";
import { total } from "../../lib/money";
import { Button } from "../../ui/Button";
import { Input } from "../../ui/Input";
import { Row } from "./Row";

export function OrderList({ order }: { order: Order }) {
  const id = useId();
  const [text, setText] = useState(total(order));
  return (
    <Frame>
      <label for={id}>Total</label>
      <Input id={id} value={text} onValue={setText} />
      <ul>
        <Row />
      </ul>
      <Button>Save</Button>
    </Frame>
  );
}
`,
  "src/pages/OrdersPage.tsx": `import type { Order } from "../api";
import { OrderList } from "../features/orders/OrderList";
import { Frame } from "../layouts/Frame";
import { total } from "../lib/money";
import { Button } from "../ui/Button";

const order: Order = { id: "1", total: 1 };

export function OrdersPage() {
  return (
    <Frame>
      <Button>{total(order)}</Button>
      <OrderList order={order} />
    </Frame>
  );
}
`,
  "src/test/server.ts": `import type { Order } from "../api";
import { total } from "../lib/money";

export const serve = (order: Order) => total(order);
`,
  "src/features/orders/Row.test.tsx": `import { expect, test } from "vitest";
import { serve } from "../../test/server";
import { Row } from "./Row";

test("row", () => {
  expect({ row: { id: "1" }, serve, Row }).toEqual({ row: { id: expect.any(String) }, serve, Row: expect.objectContaining({ name: expect.any(String) }) });
});
`,
  "src/lib/cx.ts": `export const cx = (...names: (string | false)[]) => names.filter(Boolean).join(" ");
`,
  "src/lib/alias.ts": `import { total } from "@/lib/money";

export const aliased = total;
`,

  // Directions of imports.
  "src/features/billing/Invoice.tsx": `import { Row } from "../orders/Row"; // want boundaries/dependencies another feature
import { OrdersPage } from "../../pages/OrdersPage"; // want boundaries/dependencies knows nothing of pages
import { App } from "../../App"; // want boundaries/dependencies knows nothing of pages
import { serve } from "../../test/server"; // want boundaries/dependencies is for tests

export const used = [Row, OrdersPage, App, serve];
`,
  "src/features/billing/indirect.ts": `export { Row } from "../orders/Row"; // want boundaries/dependencies another feature
export const later = () => import("../orders/OrderList"); // want boundaries/dependencies another feature
`,
  "src/features/billing/extension.ts": `import { Row } from "../orders/Row.js"; // want boundaries/dependencies another feature

export const used = Row;
`,
  "src/features/orders/orders.css": `.row { color: red; }
`,
  "src/features/orders/icon.svg": `<svg xmlns="http://www.w3.org/2000/svg" />
`,
  "src/features/orders/assets.ts": `import "./orders.css";
import icon from "./icon.svg";

export const own = icon;
`,
  "src/features/billing/assets.ts": `import "../orders/orders.css"; // want boundaries/dependencies another feature
import icon from "../orders/icon.svg"; // want boundaries/dependencies another feature
import address from "../orders/icon.svg?url"; // want boundaries/dependencies another feature

export const foreign = [icon, address];
`,
  "src/features/billing/alias.ts": `import { Row } from "@/features/orders/Row"; // want boundaries/dependencies another feature

export const used = Row;
`,
  "src/layouts/Wrong.tsx": `import type { Order } from "../api"; // want boundaries/dependencies show what they are given
import { OrderList } from "../features/orders/OrderList"; // want boundaries/dependencies through props
import { OrdersPage } from "../pages/OrdersPage"; // want boundaries/dependencies through props

export const used = (order: Order) => [order, OrderList, OrdersPage];
`,
  "src/ui/Wrong.tsx": `import type { Order } from "../api"; // want boundaries/dependencies show what they are given
import { OrderList } from "../features/orders/OrderList"; // want boundaries/dependencies knows no other layer
import { Frame } from "../layouts/Frame"; // want boundaries/dependencies knows no other layer
import { OrdersPage } from "../pages/OrdersPage"; // want boundaries/dependencies knows no other layer

export const used = (order: Order) => [order, OrderList, Frame, OrdersPage];
`,
  "src/lib/wrong.ts": `import { OrderList } from "../features/orders/OrderList"; // want boundaries/dependencies below every layer
import { Frame } from "../layouts/Frame"; // want boundaries/dependencies below every layer
import { Button } from "../ui/Button"; // want boundaries/dependencies below every layer

export const used = [OrderList, Frame, Button];
`,
  "src/pages/WrongPage.tsx": `import { App } from "../App"; // want boundaries/dependencies knows nothing of the app

export const used = App;
`,
  "src/test/wrong.ts": `import { OrderList } from "../features/orders/OrderList"; // want boundaries/dependencies serve every layer

export const used = OrderList;
`,
  "src/components/Card.tsx": `export const card = 1; // want no-restricted-syntax pages, features/<name>, layouts, ui or lib
`,
  "src/features/loose.ts": `export const loose = 1; // want no-restricted-syntax pages, features/<name>, layouts, ui or lib
`,

  // Requests.
  "src/features/orders/load.ts": `export const load = () => fetch("/api/orders"); // want no-restricted-globals preact-query.gen.ts
export const other = () => window.fetch("/api/orders"); // want no-restricted-globals preact-query.gen.ts
export const third = () => globalThis.fetch("/api/orders"); // want no-restricted-globals preact-query.gen.ts
`,
  "src/start.ts": `export const load = () => fetch("/api/orders"); // want no-restricted-globals preact-query.gen.ts
`,
  "src/lib/request.ts": `export const load = () => fetch("https://example.com");
`,
  "src/features/orders/load.test.ts": `export const load = () => fetch("/api/orders");
`,

  // React.
  "src/lib/react.ts": `import { useState } from "react"; // want no-restricted-imports preact/hooks
import { render } from "react-dom"; // want no-restricted-imports preact/hooks
import { forwardRef } from "preact/compat"; // want no-restricted-imports preact/hooks

export const used: unknown[] = [useState, render, forwardRef];
`,

  "src/lib/compat.ts": `export const compat = () => import("preact/compat"); // want no-restricted-syntax preact/hooks
`,
  "src/components/lazy.ts": `export const card = 1; // want no-restricted-syntax pages, features/<name>, layouts, ui or lib
export const later = () => import("react-dom/client"); // want no-restricted-syntax preact/hooks
`,

  // The look of the app.
  "src/features/orders/Raw.tsx": `export const raw = [
  <button type="button">Save</button>, // want no-restricted-syntax ui/Button
  <input aria-label="Name" />, // want no-restricted-syntax ui/Input
  <textarea aria-label="Note" />, // want no-restricted-syntax ui/Textarea
  <select aria-label="Status" />, // want no-restricted-syntax ui/Select
  <dialog aria-label="Order" />, // want no-restricted-syntax ui/Dialog
  <table />, // want no-restricted-syntax ui/Table
  <p class="flex text-ink-2 hover:bg-hover">text</p>,
];
`,
  "src/features/orders/made.ts": `import { createElement, h } from "preact";

export const made = [
  createElement("button", null), // want no-restricted-syntax ui/Button
  h("table", null), // want no-restricted-syntax ui/Table
  h("p", null),
];
`,
  "src/ui/Look.tsx": `import { cx } from "../lib/cx";

const isOpen = true;
export const words = ["to-do", "text-only", "via-email", "from-scratch", "rounded-up", "A to-do that is text-only", "from-step-2"];
const kind: string = "bg-1";
const tones = { good: "bg-panel hover:bg-hover", bad: "bg-brand-500 p-2" }; // want local/classes colour does not exist here
export const look = [
  <p class="p-2 dark:bg-page" />, // want local/classes leave dark: out
  <p class="p-2 max-dark:bg-page" />, // want local/classes leave dark: out
  <p class="p-2 hover:bg-blue-700" />, // want local/classes colour does not exist here
  <p class="bg-blue-600!" />, // want local/classes colour does not exist here
  <p class="!bg-blue-600" />, // want local/classes colour does not exist here
  <p class="border-x-red-500" />, // want local/classes colour does not exist here
  <p class="ring-offset-red-500" />, // want local/classes colour does not exist here
  <p class={isOpen ? "text-white" : "text-ink"} />, // want local/classes colour does not exist here
  <p class={\`border-gray-200/50 \${isOpen}\`} />, // want local/classes colour does not exist here
  <p class={cx("p-2", isOpen && "text-muted")} />, // want local/classes colour does not exist here
  <p class="bg-[#ff0000]" />, // want local/classes only in src/styles.css
  <p class="bg-[red]" />, // want local/classes only in src/styles.css
  <p class="[color:red]" />, // want local/classes only in src/styles.css
  <p class="shadow-[0_0_2px_rgb(0_0_0)]" />, // want local/classes only in src/styles.css
  <p class="text-2xl" />, // want local/classes sizes of texts
  <p class="text-3xl!" />, // want local/classes sizes of texts
  <p class="text-[17px]" />, // want local/classes sizes of texts
  <p class="rounded" />, // want local/classes sizes of texts
  <p class="shadow" />, // want local/classes sizes of texts
  <p class="flx" />, // want local/classes flx is no class
  <p style={{ color: "red" }} />, // want no-restricted-syntax <progress>
  <p dangerouslySetInnerHTML={{ __html: tones.good }} />, // want no-restricted-syntax show it as text
  <p class="popup group/row max-w-[44ch] border-line-strong text-xl shadow-pop bg-[color-mix(in_oklab,var(--color-accent),var(--color-ink)_9%)]">A text about dark: colours and white-space</p>,
  <p class={\`p-\${isOpen} \${kind}-x flex\`} title="flx rounded shadow" id={kind === "none" ? "flx" : "b"} />,
  <p class={kind === "none" ? "flex" : "grid"} />,
];
`,

  // Bugs.
  "src/lib/bugs.ts": `export const anything = (value: any) => value as unknown; // want @typescript-eslint/no-explicit-any any

const save = () => Promise.resolve();

export function forget() {
  save(); // want @typescript-eslint/no-floating-promises awaited
}

export function listen(target: EventTarget) {
  target.addEventListener("click", async () => save()); // want @typescript-eslint/no-misused-promises Promise returned
}
`,
  "src/features/orders/Hooks.tsx": `import { useEffect, useState } from "preact/hooks";

export function Hooks({ open, name }: { open: boolean; name: string }) {
  if (open) useState(1); // want react-hooks/rules-of-hooks conditionally
  useEffect(() => {
    document.title = name;
  }, []); // want react-hooks/exhaustive-deps name
  return null;
}
`,

  // Accessibility.
  "src/ui/Picture.tsx": `export const picture = <img src="a.png" />; // want jsx-a11y-x/alt-text alt
export const clickable = <div role="button" tabIndex={0} onClick={() => {}}>open</div>; // want jsx-a11y-x/click-events-have-key-events keyboard
export const label = <label>Name</label>; // want jsx-a11y-x/label-has-associated-control control
`,
};

// The rules that are expected to report on a sample.
const rules = [
  "@typescript-eslint/no-explicit-any",
  "@typescript-eslint/no-floating-promises",
  "@typescript-eslint/no-misused-promises",
  "boundaries/dependencies",
  "jsx-a11y-x/alt-text",
  "jsx-a11y-x/click-events-have-key-events",
  "jsx-a11y-x/label-has-associated-control",
  "local/classes",
  "no-restricted-globals",
  "no-restricted-imports",
  "no-restricted-syntax",
  "react-hooks/exhaustive-deps",
  "react-hooks/rules-of-hooks",
];

let project: string;
let results: ESLint.LintResult[];

beforeAll(async () => {
  project = await realpath(await mkdtemp(path.join(tmpdir(), "eslint-")));
  const web = import.meta.dirname;
  for (const name of ["eslint.config.js", "eslint.classes.js", "eslint.resolver.js", "tsconfig.json", "package.json"]) {
    await cp(path.join(web, name), path.join(project, name));
  }
  await mkdir(path.join(project, "src"));
  await cp(path.join(web, "src/styles.css"), path.join(project, "src/styles.css"));
  // A project may add an alias, which the layer rules have to follow.
  const tsconfig = path.join(project, "tsconfig.json");
  const options = '"compilerOptions": {';
  const original = await readFile(tsconfig, "utf8");
  expect(original).toContain(options);
  await writeFile(tsconfig, original.replace(options, `${options} "paths": { "@/*": ["./src/*"] },`));
  await symlink(path.join(web, "node_modules"), path.join(project, "node_modules"));
  for (const [name, content] of Object.entries(samples)) {
    await mkdir(path.dirname(path.join(project, name)), { recursive: true });
    await writeFile(path.join(project, name), content);
  }
  results = await new ESLint({ cwd: project }).lintFiles(["."]);
}, 60_000);

afterAll(() => rm(project, { recursive: true, force: true }));

describe("eslint.config.js", () => {
  test("reports what it should, and nothing else", () => {
    const wanted = Object.entries(samples).flatMap(([file, content]) =>
      content.split("\n").flatMap((line, i) => {
        const [, rule, message] = /\/\/ want (\S+) (.+)$/.exec(line) ?? [];
        return rule && message ? [{ place: `${file}:${i + 1}`, rule, message }] : [];
      }),
    );
    const reported = results.flatMap(({ filePath, messages }) =>
      messages.map((m) => ({ place: `${path.relative(project, filePath)}:${m.line}`, rule: m.ruleId, message: m.message })),
    );
    const matches = (w: (typeof wanted)[number], r: (typeof reported)[number]) => w.place === r.place && w.rule === r.rule && r.message.includes(w.message);

    expect(rules.filter((rule) => !wanted.some((w) => w.rule === rule))).toEqual([]);
    expect({
      notReported: wanted.filter((w) => !reported.some((r) => matches(w, r))),
      unexpected: reported.filter((r) => !wanted.some((w) => matches(w, r))),
    }).toEqual({ notReported: [], unexpected: [] });
  });
});

describe("prettier.config.js", () => {
  const file = path.join(import.meta.dirname, "src/lib/sample.ts");
  const formatted = async (source: string) => check(source, { ...(await resolveConfig(file)), filepath: file });

  test("accepts long lines and reports what is not formatted", async () => {
    const long = `export const letters = ["${"a".repeat(60)}", "${"b".repeat(60)}"];\n`;
    expect(await formatted(long)).toBe(true);
    expect(await formatted("export const a = 'a'\n")).toBe(false);
  });

  test("leaves the generated client and test data alone", async () => {
    const ignorePath = path.join(import.meta.dirname, ".prettierignore");
    for (const name of ["src/api/sdk.gen.ts", "src/testdata/bad.ts"]) {
      expect(await getFileInfo(path.join(import.meta.dirname, name), { ignorePath }), name).toMatchObject({ ignored: true });
    }
  });
});
