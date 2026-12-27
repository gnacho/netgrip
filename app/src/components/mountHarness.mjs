/* global clearInterval, clearTimeout, setImmediate, setInterval, setTimeout, URL */
// Shared mount harness: the real components in the real React, over the few DOM
// calls react-dom makes to mount them, with no browser and no DOM library
// (#1606, extracted from rollback.test.mjs for #1796).
//
// Everything here runs when the module is imported, because the globals have to
// be in place before react-dom is loaded.
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

class FakeNode {
  constructor(nodeType, name, doc) {
    Object.assign(this, {
      nodeType, nodeName: name.toUpperCase(), tagName: name.toUpperCase(), ownerDocument: doc,
      childNodes: [], parentNode: null, attrs: {}, style: { setProperty() {} },
      namespaceURI: "http://www.w3.org/1999/xhtml",
    });
  }
  get firstChild() { return this.childNodes[0] ?? null; }
  get lastChild() { return this.childNodes.at(-1) ?? null; }
  set textContent(text) { this.childNodes = []; this.text = text; }
  insertBefore(child, ref) {
    child.parentNode?.removeChild(child);
    this.childNodes.splice(ref ? this.childNodes.indexOf(ref) : this.childNodes.length, 0, child);
    child.parentNode = this;
    return child;
  }
  appendChild(child) { return this.insertBefore(child, null); }
  removeChild(child) {
    this.childNodes.splice(this.childNodes.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  removeAttribute(name) { delete this.attrs[name]; }
  addEventListener() {}
  removeEventListener() {}
  querySelector() { return null; }
  find(match) {
    return [...(match(this) ? [this] : []), ...this.childNodes.flatMap((c) => c.find(match))];
  }
}

const document = new FakeNode(9, "#document", null);
document.createElement = (name) => new FakeNode(1, name, document);
document.createElementNS = (_ns, name) => new FakeNode(1, name, document);
document.createTextNode = (text) => Object.assign(new FakeNode(3, "#text", document), { text });
document.hidden = false;
document.documentElement = document.appendChild(document.createElement("html"));
document.body = document.documentElement.appendChild(document.createElement("body"));
document.activeElement = document.body;
document.defaultView = globalThis.window = {
  document,
  location: { hostname: "router.lan", port: "", protocol: "http:", search: "", origin: "http://router.lan" },
  HTMLIFrameElement: class {},
  // Nothing matches, which is the desktop layout: useMediaQuery asks for
  // .matches on mount and then subscribes, so both have to be here or the page
  // throws before it renders anything.
  matchMedia: (media) => ({
    media, matches: false, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {},
    dispatchEvent: () => false,
  }),
  addEventListener() {},
  removeEventListener() {},
  // Looked up on every call, so the component runs on the mocked clock.
  setTimeout: (...args) => setTimeout(...args),
  clearTimeout: (id) => clearTimeout(id),
  setInterval: (...args) => setInterval(...args),
  clearInterval: (id) => clearInterval(id),
};
globalThis.document = document;
globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

export const vite = await createServer({
  root: fileURLToPath(new URL("../..", import.meta.url)),
  configFile: false,
  logLevel: "error",
  appType: "custom",
  server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  optimizeDeps: { noDiscovery: true },
});

export const react = await import("react");
export const reactDom = await import("react-dom/client");
export { document };

/** Forgets the module-level state of the files a test needs fresh. */
export function invalidate(stateful) {
  for (const [file, modules] of vite.moduleGraph.fileToModulesMap) {
    if (stateful.test(file)) for (const m of modules) vite.moduleGraph.invalidateModule(m);
  }
}

/** Lets React's microtasks and the fetch promises run. */
export const settle = async () => {
  for (let i = 0; i < 4; i++) await new Promise((r) => setImmediate(r));
};

/** Fires a React prop on a node found in the tree, the way a user would. */
export function fireProp(node, prop, ...args) {
  const props = node[Object.keys(node).find((k) => k.startsWith("__reactProps"))];
  return props[prop](...args);
}
