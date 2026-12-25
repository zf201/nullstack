// The rule local/classes: it asks Tailwind which classes exist with src/styles.css,
// so that a class without effect is found, and no list has to follow the tokens.
import { readFileSync } from "node:fs";
import path from "node:path";
import { __unstable__loadDesignSystem as loadDesignSystem } from "tailwindcss";

const src = `${import.meta.dirname}/src`;
const styles = readFileSync(`${src}/styles.css`, "utf8");
const tailwind = await loadDesignSystem(styles, {
  base: src,
  loadStylesheet: (id, base) => {
    const file = id === "tailwindcss" ? `${import.meta.dirname}/node_modules/tailwindcss/index.css` : path.join(base, id);
    return Promise.resolve({ path: file, base: path.dirname(file), content: readFileSync(file, "utf8") });
  },
});

const own = new Set([...styles.matchAll(/\.([a-z][\w-]*)/g)].map(([, name]) => name)); // such as .popup
const known = new Map();
const exists = (name) => {
  if (!known.has(name)) known.set(name, own.has(name) || /^(group|peer)(\/|$)/.test(name) || tailwind.candidatesToCss([name])[0] !== null);
  return known.get(name);
};

const colours =
  "black|white|gr[ae]y|silver|red|maroon|crimson|tomato|orange|gold|yellow|lime|green|olive|teal|cyan|aqua|turquoise|blue|navy|indigo|purple|violet|magenta|fuchsia|pink|brown|beige";
const ownColour = new RegExp(`#[\\da-f]{3,8}\\b|(^|[\\s_,:(])(rgb|hsl|hwb|lab|lch|oklab|oklch)a?\\(|(^|[\\s_,:])[a-z]*(${colours})($|[\\s_,])`, "i");
const property = "(bg|text|border(-[trblxyse])?|divide|outline|ring(-offset)?|inset-ring|fill|stroke|from|via|to|decoration|accent|caret|placeholder)";
const looksLikeColour = new RegExp(`^${property}-[a-z]+(-\\d+)?(/\\d+)?$`);
const looksLikeSize = /^(text-(\d*x[sl]|sm|base|md|lg)|(rounded|shadow)(-[\w-]+)?)$/;
// Stricter, for all other texts: "text-only" and "to-do" are words.
const isSurelyColour = new RegExp(`^${property}-((black|white)|[a-z]+-(50|[1-9]00|950))(/\\d+)?$`);
const isSurelySize = /^(text|rounded|shadow)-(\d*x[sl]|sm|md|lg)$/;

const messages = {
  dark: "A colour of src/styles.css has a value for each theme already, so leave dark: out.",
  ownColour: "Colours are only in src/styles.css: use one of them, or add one there with a value for each theme.",
  colour: "This colour does not exist here. Use one of src/styles.css, such as text-ink-2, bg-panel or text-danger-ink.",
  size: "This size does not exist here. The sizes of texts, corners and shadows are in src/styles.css.",
  unknown: "{{ name }} is no class of Tailwind or src/styles.css, so it does nothing.",
};

/** Says what is wrong with one class. Outside of class="…" only what is certainly meant as a class counts. */
function problemOf(name, isClass) {
  const bare = name.replace(/^(.*:)?(?![^[]*\])/, "").replace(/^!|!$/g, "");
  if (/(^|:)(max-|not-)?dark:[a-z[]/.test(name) && (isClass || exists(name))) return "dark";
  const inBrackets = /\[(.*)\]/.exec(name.replace(/^\[[^\]]*\]:/, ""))?.[1] ?? "";
  if ((isClass || exists(name)) && ownColour.test(inBrackets.replace(/var\([^)]*\)/g, ""))) return "ownColour";
  if ((isClass || exists(name)) && /^(text|rounded(-\w+)?)-\[[\d.]/.test(bare)) return "size";
  if (exists(name)) return;
  if ((isClass ? looksLikeSize : isSurelySize).test(bare)) return "size";
  if ((isClass ? looksLikeColour : isSurelyColour).test(bare)) return "colour";
  return isClass ? "unknown" : undefined;
}

/** Reports whether a text is in class="…" or an argument of cx. */
function isInClasses(node) {
  for (let { parent } = node, child = node; parent; child = parent, parent = parent.parent) {
    if (parent.type === "JSXAttribute") return /class$/i.test(parent.name.name);
    if (parent.type === "CallExpression") return parent.callee.name === "cx";
    if (parent.type === "BinaryExpression" || (parent.type === "ConditionalExpression" && parent.test === child)) return false; // is only compared
    if (/Function|Property|Statement|Declarator|MemberExpression/.test(parent.type)) return false;
  }
  return false;
}

export const classes = {
  meta: { type: "problem", messages, schema: [] },
  create(context) {
    const check = (node, text) => {
      const isClass = isInClasses(node);
      for (const name of new Set(text.split(/\s+/).filter(Boolean))) {
        const messageId = problemOf(name, isClass);
        if (messageId) context.report({ node, messageId, data: { name } });
      }
    };
    return {
      Literal(node) {
        if (typeof node.value === "string" && !/^(Import|Export)/.test(node.parent.type)) check(node, node.value);
      },
      TemplateElement(node) {
        // What touches a ${…} is only a part of a class.
        const { quasis } = node.parent;
        const start = node === quasis[0] ? "" : "\\S*";
        const end = node === quasis.at(-1) ? "" : "\\S*";
        check(node, node.value.raw.replace(new RegExp(`^${start}`), "").replace(new RegExp(`${end}$`), ""));
      },
    };
  },
};
