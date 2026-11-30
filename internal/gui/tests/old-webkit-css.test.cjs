const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");

const assets = path.resolve(__dirname, "../assets");
const modernHas = /^@supports\s+selector\(\s*:has\(\*\)\s*\)$/i;
const legacyFocus = /^@supports\s+not\s+selector\(\s*:focus-visible\s*\)$/i;
const focusVisible = /:focus-visible\b/i;
const notFocusVisible = /:not\(\s*:focus-visible\s*\)/i;

function splitSelectors(selector) {
  const parts = [];
  let depth = 0, start = 0;
  for (let index = 0; index < selector.length; index++) {
    const token = selector[index];
    if (token === "(" || token === "[") depth++;
    else if (token === ")" || token === "]") depth--;
    else if (token === "," && !depth) {
      parts.push(selector.slice(start, index).trim());
      start = index + 1;
    }
  }
  parts.push(selector.slice(start).trim());
  return parts;
}

function checkCSS(file, source) {
  const css = source.replace(/\/\*[\s\S]*?\*\/|"(?:\\[\s\S]|[^"\\])*"|'(?:\\[\s\S]|[^'\\])*'/g, (text) => text.replace(/[^\n]/g, " "));
  const bad = [];
  const at = (offset) => `${file}:${css.slice(0, offset).split("\n").length}`;
  const blocks = [];
  const focusFallbacks = new Set(), needsFallback = [];
  for (const match of css.matchAll(/([^{};]*)([{};])/g)) {
    const [, prelude, token] = match;
    if (token === "}") { blocks.pop(); continue; }
    if (token !== "{") continue;
    const selector = prelude.trim();
    if (selector && !selector.startsWith("@")) {
      const location = at(match.index + prelude.indexOf(selector));
      const report = (problem) => bad.push(`${location} ${problem}: ${selector.slice(0, 100)}`);
      if (/:has\(/i.test(selector) && !blocks.some((block) => modernHas.test(block))) report(":has() (Safari 15.4) outside @supports selector(:has(*))");
      const parts = splitSelectors(selector);
      if (parts.some((part) => focusVisible.test(part)) && !parts.every((part) => focusVisible.test(part))) report(":focus-visible drops the selector list before Safari 15.4");
      if (/:(?:is|where)\([^{}]*:focus-visible\b/i.test(selector)) {
        for (const func of selector.matchAll(/:(?:is|where)\(/gi)) {
          let depth = 1, end = func.index + func[0].length;
          for (; end < selector.length && depth; end++) {
            if (selector[end] === "(") depth++;
            else if (selector[end] === ")") depth--;
          }
          if (focusVisible.test(selector.slice(func.index + func[0].length, end - 1))) {
            report(":focus-visible inside :is() or :where()");
            break;
          }
        }
      }
      const scope = blocks.filter((block) => !legacyFocus.test(block)).join("\n");
      for (const part of parts) {
        if (blocks.some((block) => legacyFocus.test(block))) focusFallbacks.add(`${scope}\n${part}`);
        if (notFocusVisible.test(part)) needsFallback.push([location, `${scope}\n${part.replace(/:not\(\s*:focus-visible\s*\)/gi, ":not(:focus)")}`, part]);
      }
    }
    blocks.push(selector);
  }
  for (const [location, fallback, selector] of needsFallback) {
    if (!focusFallbacks.has(fallback)) bad.push(`${location} :not(:focus-visible) with no matching :not(:focus) fallback: ${selector}`);
  }
  const each = (pattern, message) => {
    for (const match of css.matchAll(pattern)) bad.push(`${at(match.index)} ${message}: ${match[0].trim().slice(0, 90)}`);
  };
  each(/[\d.]+(dvh|svh|lvh|dvw|svw|lvw)\b/g, "dynamic viewport units (Safari 15.4)");
  each(/[^{}]*&[^{}]*\{/g, "nesting (Safari 16.5)");
  if (/@container\b/.test(css) && !/@supports not \(container-type: inline-size\)/.test(css)) bad.push(`${file}: @container (Safari 16) with no @supports not (container-type: inline-size) fallback`);
  if (!/@supports not \(grid-template-columns: subgrid\)/.test(css)) each(/grid-template-columns:\s*subgrid/g, "grid-template-columns: subgrid (Safari 16) with no fallback");
  if (/--[\w-]+:\s*color-mix\(/.test(css) && !/@supports not \(color: color-mix\(/.test(css)) bad.push(`${file}: a custom property with color-mix() (Safari 16.2) and no @supports not (color: color-mix(…)) fallback`);
  return bad;
}

async function checkStyles(root) {
  const files = (await fs.readdir(root, { recursive: true })).map((file) => file.split(path.sep).join("/")).filter((file) => file.endsWith(".css")).sort();
  const bad = [];
  for (const file of files) bad.push(...checkCSS(file, await fs.readFile(path.join(root, file), "utf8")));
  return bad;
}

test("the styles hold up in Safari 15.0, including built-in plugins", async () => {
  assert.deepEqual(await checkStyles(assets), []);
});

test("the Safari CSS guard reaches nested styles and reports the dropped rules", async (context) => {
  const os = require("node:os");
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "magpie-old-webkit-css-"));
  const plugin = path.join(root, "plugins", "example");
  await fs.mkdir(plugin, { recursive: true });
  const stylesheet = path.join(plugin, "page.css");
  await fs.writeFile(stylesheet, `/* multiline\ncomment */\n@media (hover: hover) { .row:hover, .row:focus-visible { opacity: 1; } }\n.row:has(> .note) { padding: 0; }`);
  context.after(async () => {
    await fs.unlink(stylesheet);
    await fs.rmdir(plugin);
    await fs.rmdir(path.dirname(plugin));
    await fs.rmdir(root);
  });
  assert.deepEqual((await checkStyles(root)).map((message) => message.split(" ")[0]), ["plugins/example/page.css:3", "plugins/example/page.css:4"]);
});

test("the Safari CSS guard accepts isolated focus and gated enhancement rules", () => {
  assert.deepEqual(checkCSS("sample.css", `
    [aria-label="x, :focus-visible"], .row:hover { opacity: 1; }
    .row:focus-visible, .control:focus-visible { opacity: 1; }
    :is(.row, .control):focus-visible { opacity: 1; }
    .row:not(:focus-visible) { opacity: 0; }
    @supports not selector(:focus-visible) { .row:not(:focus) { opacity: 0; } }
    @supports selector(:has(*)) { .row:has(> .note) { padding: 0; } }
  `), []);
  assert.equal(checkCSS("sample.css", `
    .row:where(:is(.one, .two), :focus-visible) { opacity: 1; }
    .row:not(:focus-visible) { opacity: 0; }
    @supports not selector(:focus-visible) { .other:not(:focus) { opacity: 0; } }
  `).length, 2);
});
