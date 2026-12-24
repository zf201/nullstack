import { readdirSync, readFileSync, writeFileSync } from "node:fs";

// Writes src/ui/README.md, the index of what an interface is made of, from the
// comments that have an @example. Run it with: npm run gen:ui

const folders = [
  { name: "layouts", title: "Pages and dialogs" },
  { name: "ui", title: "Components" },
  { name: "lib", title: "Hooks and helpers" },
];

const head = `<!-- Generated from the comments in the code by ui-readme.ts. DO NOT EDIT. Change the comment, then run: npm run gen:ui -->

# What an interface is made of

Look here before you write interface code. Everything is shown in every state at /dev/ui while the app runs with \`null dev\`. How it fits together, and how to make a page and a form: docs/frontend.md.
`;

const documented = /^\/\*\*\n((?: \*.*\n)+?) \*\/\nexport (?:async )?(?:function|const) (\w+)/gm;

export function readme(): string {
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
  return [head, ...parts, `## Icons\n\n${icons.join(", ")}. To add one, see the comment in src/ui/icons.tsx.\n`].join("\n");
}

if (import.meta.main) writeFileSync(process.argv[2] ?? `${import.meta.dirname}/src/ui/README.md`, readme());
