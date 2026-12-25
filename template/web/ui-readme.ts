import { readdirSync, readFileSync, writeFileSync } from "node:fs";

// Writes src/ui/README.md, the index of what an interface is made of, from the
// comments that have an @example. Run it with: null gen

const folders = [
  { name: "layouts", title: "Pages and dialogs" },
  { name: "ui", title: "Components" },
  { name: "lib", title: "Hooks and helpers" },
];

const head = `<!-- Generated from the comments in the code by ui-readme.ts. DO NOT EDIT. Change the comment, then run: null gen -->

# What an interface is made of

Look here before you write interface code. Everything is shown in every state at /dev/ui while the app runs with \`null dev\`.
`;

const recipes = (form: string) => `## How to make a page

\`null make module\` writes all of this for a new module, in \`src/features/<name>\`. By hand, start from the files of a module that has them:

1. A list: \`<Type>List.tsx\`. \`ListPage\` shows it in every state; the operation answers \`{ items, next }\`.
2. One record: \`<Type>Details.tsx\`, and \`useDelete<Type>.ts\` for deleting.
3. Return it from a page in \`src/pages\`, add the page to \`src/App.tsx\`, and to \`src/nav.ts\` if it belongs in the sidebar.

## How to make a form

This one adds and changes an order. In a feature, \`save\` is the \`mutateAsync\` of a mutation: the \`<Type>Form.tsx\` of a module shows that, what to refresh, and \`reload\` for when two people change the same record.

\`\`\`tsx
${form.trimEnd()}
\`\`\`

- **Names:** each value has the name that the API gives it, and a \`Field\`. Then its errors appear there. Everything else appears at the top of the form.
- **A record:** \`SearchPicker\`. The value is the record, or its ID and name; send the ID.
- **A day:** \`type="date"\`. The value is text such as 2026-12-24, as in the API. If it is optional, send \`dueOn || null\`, or what the API wants for none.
- **A number:** \`inputMode="numeric"\`. The value is text: send \`parseWhole("quantity", quantity)\`, and for an optional one \`quantity.trim() === "" ? null : parseWhole("quantity", quantity)\`. It refuses what is empty or no whole number, at the field. **Money:** \`inputMode="decimal"\`, \`parseMoney\` and \`moneyText\`. Not \`type="number"\`: some browsers read "12,50" as 1250.
- **A file:** \`FileInput\`. **A few fixed values:** \`Select\`. **Yes or no:** \`Checkbox\`.
- **Addresses from data:** \`Link\`, never \`<a href={…}>\`: only http, https and mailto are safe.
`;

const documented = /^\/\*\*\n((?: \*.*\n)+?) \*\/\nexport (?:async )?(?:function|const) (\w+)/gm;

function readme(): string {
  const src = `${import.meta.dirname}/src`;
  const parts = folders.map(({ name, title }) => {
    const entries = readdirSync(`${src}/${name}`)
      .filter((file) => /\.tsx?$/.test(file) && !file.includes(".test."))
      .flatMap((file) =>
        [...readFileSync(`${src}/${name}/${file}`, "utf8").matchAll(documented)].flatMap(([, comment = "", what = ""]) => {
          const [text = "", example] = comment.replace(/^ \* ?/gm, "").split("@example\n");
          if (example === undefined) return [];
          const from = `${name}/${file.replace(/\.tsx?$/, "")}`;
          return [{ what, entry: `### ${what}\n\n\`src/${from}\`: ${text.trim().replaceAll("\n", " ")}\n\n\`\`\`tsx\n${example.trimEnd()}\n\`\`\`\n` }];
        }),
      )
      .sort((a, b) => (a.what < b.what ? -1 : 1));
    return `## ${title}\n\n${entries.map(({ entry }) => entry).join("\n")}`;
  });
  const icons = [...readFileSync(`${src}/ui/icons.tsx`, "utf8").matchAll(/^ {2}"?([a-z][\w-]*)"?: /gm)].map(([, icon]) => icon);
  const form = readFileSync(`${src}/pages/dev/OrderForm.tsx`, "utf8");
  return [head, recipes(form), ...parts, `## Icons\n\n${icons.join(", ")}. To add one, see the comment in src/ui/icons.tsx.\n`].join("\n");
}

writeFileSync(process.argv[2] ?? `${import.meta.dirname}/src/ui/README.md`, readme());
