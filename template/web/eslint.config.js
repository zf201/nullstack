// Run: npm run lint --prefix web
// The layers are described in AGENTS.md. eslint.test.ts proves that these rules
// report; a new rule needs a sample there.
import { defineConfig, globalIgnores } from "eslint/config";
import boundaries from "eslint-plugin-boundaries";
import a11y from "eslint-plugin-jsx-a11y-x";
import hooks from "eslint-plugin-react-hooks";
import tseslint from "typescript-eslint";
import { classes } from "./eslint.classes.js";

/** The folders of src, from the top layer to the bottom one. */
const layers = [
  { category: "app", pattern: "src/*" }, // App.tsx and main.tsx
  { category: "pages", pattern: "src/pages/**" },
  { category: "features", pattern: "src/features/*/**", capture: ["feature"] },
  { category: "layouts", pattern: "src/layouts/**" },
  { category: "ui", pattern: "src/ui/**" },
  { category: "lib", pattern: "src/lib/**" },
  { category: "api", pattern: "src/api/**" }, // generated
  { category: "test", pattern: "src/test/**" }, // helpers of the tests
  { category: "tests", pattern: "src/**/*.test.{ts,tsx}" },
];

// no-restricted-imports does not see import(). A file has one list of
// no-restricted-syntax, so every block that sets the rule names all it needs.
const noReact = "Import from preact or preact/hooks; there is no preact/compat, so choose a library made for Preact.";
const noLazyReact = { selector: "ImportExpression[source.value=/^(react|react-dom|preact\\u002Fcompat)(\\u002F|$)/]", message: noReact };

// What an app is made of is in src/ui, so that a button looks and works the same
// everywhere. A new element here needs a sample in eslint.test.ts.
const components = {
  button: 'Use <Button> from ui/Button, with variant="plain" where it needs a look of its own.',
  input: "Use <Input> from ui/Input, or <Checkbox>, <FileInput>, <SearchInput> or <SearchPicker>.",
  select: "Use <Select> from ui/Select, or <SearchPicker> for records from the API.",
  textarea: "Use <Textarea> from ui/Textarea.",
  dialog: "Use <Dialog> from ui/Dialog, <FormDialog> from layouts/FormDialog, or confirm from ui/Confirm.",
  table: "Use <Table> from ui/Table, or <ListPage> from layouts/ListPage.",
};
const onlyInUi = Object.entries(components).flatMap(([element, message]) => [
  { selector: `JSXOpeningElement[name.name="${element}"]`, message },
  { selector: `CallExpression[callee.name=/^(h|createElement)$/][arguments.0.value="${element}"]`, message },
]);

const look = [
  {
    selector: 'JSXAttribute[name.name="style"]',
    message:
      "Use classes, so that sizes and colours stay those of src/styles.css. For a measure from data, such as a progress bar, use <progress> or an <svg>.",
  },
  {
    selector: "JSXAttribute[name.name='dangerouslySetInnerHTML']",
    message: "Text from data could run as part of this page: show it as text, or make elements of it.",
  },
];

const of = (categories) => ({ file: { categories } });

const forbidden = (from, to, message) => ({ from: of(from), disallow: { to: of(to) }, message });

export default defineConfig(
  globalIgnores(["dist", "src/api"]),
  {
    files: ["**/*.{ts,tsx}"],
    extends: [tseslint.configs.recommendedTypeChecked],
    languageOptions: { parserOptions: { projectService: true, tsconfigRootDir: import.meta.dirname } },
    rules: { "@typescript-eslint/no-unused-vars": "off" }, // tsc reports them
  },
  {
    // expect.any and expect.objectContaining are typed as any.
    files: ["**/*.test.{ts,tsx}"],
    rules: { "@typescript-eslint/no-unsafe-assignment": "off" },
  },
  {
    files: ["src/**/*.{ts,tsx}"],
    plugins: { boundaries, "react-hooks": hooks, "jsx-a11y-x": a11y, local: { rules: { classes } } },
    settings: {
      "boundaries/files": layers,
      "boundaries/root-path": import.meta.dirname,
      "import/resolver": { [`${import.meta.dirname}/eslint.resolver.js`]: { tsconfig: `${import.meta.dirname}/tsconfig.json` } },
      "jsx-a11y-x": { attributes: { for: ["for", "htmlFor"] } }, // Preact takes both
    },
    rules: {
      "boundaries/dependencies": [
        "error",
        {
          default: "allow",
          // Every one of these that fits an import reports it; a later one wins.
          policies: [
            forbidden("features", "features", "A feature does not import another feature: move what both need to lib or ui, or combine the two in a page."),
            { from: of("features"), allow: { to: { file: { categories: "features", captured: { feature: "{{ from.file.captured.feature }}" } } } } },
            forbidden("features", ["pages", "app"], "A feature knows nothing of pages or the app: let the page pass in what the feature needs."),
            forbidden("layouts", ["features", "pages", "app"], "A layout knows no feature or page: let the page pass the content in through props."),
            forbidden(["layouts", "ui"], "api", "Layouts and ui show what they are given: fetch in a feature or page and pass the data in as props."),
            forbidden("ui", ["layouts", "features", "pages", "app"], "ui knows no other layer: pass what it needs in as props."),
            forbidden(
              "lib",
              ["ui", "layouts", "features", "pages", "app"],
              "lib is below every layer: move this code up to the layer that needs it, or pass it in.",
            ),
            forbidden("pages", "app", "A page knows nothing of the app: move what both need to lib."),
            forbidden(
              "test",
              ["ui", "layouts", "features", "pages", "app"],
              "Test helpers serve every layer: keep them to lib and api, and import the rest in the test itself.",
            ),
            { disallow: { to: of("test") }, message: "src/test is for tests: move what the app needs to lib." },
            { from: of(["tests", "test"]), allow: { to: of("test") } },
          ],
        },
      ],
      "local/classes": "error",
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "error",
      ...a11y.configs.recommended.rules,
      "no-restricted-imports": [
        "error",
        {
          patterns: [{ regex: "^(react|react-dom|preact/compat)(/|$)", message: noReact }],
        },
      ],
      "no-restricted-syntax": ["error", noLazyReact, ...look, ...onlyInUi],
    },
  },
  {
    files: ["src/ui/**"],
    rules: { "no-restricted-syntax": ["error", noLazyReact, ...look] },
  },
  {
    files: ["src/**/*.{ts,tsx}"],
    ignores: ["src/{lib,test}/**", "**/*.test.{ts,tsx}"],
    languageOptions: { globals: { window: "readonly" } }, // or else window.fetch passes
    rules: {
      "no-restricted-globals": [
        "error",
        {
          globals: [
            { name: "fetch", message: "Call the API with the options in src/api/@tanstack/preact-query.gen.ts, and anything else from a helper in lib." },
          ],
          checkGlobalObject: true,
        },
      ],
    },
  },
  {
    files: ["src/**/*.{ts,tsx}"],
    ignores: ["src/*.{ts,tsx}", "src/{pages,layouts,ui,lib,test}/**", "src/features/*/**"],
    rules: {
      "no-restricted-syntax": [
        "error",
        noLazyReact,
        ...look,
        ...onlyInUi,
        { selector: "Program", message: "This folder is no layer: move the file to pages, features/<name>, layouts, ui or lib." },
      ],
    },
  },
  {
    files: ["**/*.test.{ts,tsx}"],
    rules: { "local/classes": "off" }, // a test is not on the screen
  },
);
