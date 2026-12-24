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
import { Row } from "./Row";

export function OrderList({ order }: { order: Order }) {
  const id = useId();
  const [text, setText] = useState(total(order));
  return (
    <Frame>
      <label for={id}>Total</label>
      <input id={id} value={text} onInput={(event) => setText(event.currentTarget.value)} />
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
  for (const name of ["eslint.config.js", "eslint.resolver.js", "tsconfig.json", "package.json"]) {
    await cp(path.join(web, name), path.join(project, name));
  }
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
