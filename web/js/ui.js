// Building blocks of the interface: messages, forms, dialogs, segment strips
import { h, replace } from "./dom.js";
import { LANGUAGES, pick, picked, t } from "./i18n.js";

export function toast(text, kind = "") {
  const message = h("p", { class: kind }, text);
  replace(document.getElementById("toasts"), message);
  setTimeout(() => message.remove(), kind === "error" ? 7000 : 3000);
}

// Runs an action, locks the button meanwhile and shows errors.
export async function run(button, action) {
  if (button) button.disabled = true;
  try {
    return await action();
  } catch (error) {
    toast(error.message, "error");
    return undefined;
  } finally {
    if (button) button.disabled = false;
  }
}

export const button = (label, onclick, kind = "") =>
  h("button", { type: "button", class: `button ${kind}`, onclick: (event) => onclick(event.currentTarget) }, label);

let fieldCount = 0;

export function field({ label, name, hint, type = "text", options, ...rest }) {
  const id = `field-${++fieldCount}`;
  const hintId = hint && `${id}-hint`;
  const common = { id, name, "aria-describedby": hintId, onchange: rest.onchange };
  let control;
  if (options) {
    control = h("select", common, options.map(([value, text]) => h("option", { value }, text)));
    control.value = rest.value;
  } else if (type === "lines") {
    control = h("textarea", { ...common, spellcheck: "false", placeholder: rest.placeholder });
    control.value = (rest.value ?? []).join("\n");
  } else {
    control = h("input", { ...common, type, ...rest, value: String(rest.value ?? "") });
  }
  return h("div", { class: "field" }, h("label", { for: id }, label), control, hint && h("p", { class: "hint", id: hintId }, hint));
}

export const toggle = ({ label, name, checked, hint, onchange }) =>
  h("label", { class: "toggle" }, h("input", { type: "checkbox", role: "switch", name, checked, onchange }),
    h("span", {}, label), hint && h("small", { class: "hint" }, hint));

// Reads a form into an object; numbers, switches and lists keep their type.
export function values(form) {
  const result = {};
  for (const control of form.elements) {
    if (!control.name) continue;
    if (control.type === "checkbox") result[control.name] = control.checked;
    else if (control.type === "number") result[control.name] = Number(control.value);
    else if (control.tagName === "TEXTAREA") result[control.name] = control.value.split("\n").map((l) => l.trim()).filter(Boolean);
    else result[control.name] = control.value;
  }
  return result;
}

// Form with an error message right above the buttons
export function form(submitLabel, onsubmit, fields, ...extraButtons) {
  const submit = h("button", { class: "button" }, submitLabel);
  const problem = h("p", { class: "note bad", role: "alert", hidden: true });
  return h("form", {
    class: "stack",
    onsubmit: async (event) => {
      event.preventDefault();
      submit.disabled = true;
      problem.hidden = true;
      try {
        await onsubmit(values(event.target), event.target);
      } catch (error) {
        problem.textContent = error.message;
        problem.hidden = false;
      } finally {
        submit.disabled = false;
      }
    },
  }, fields, problem, h("div", { class: "buttons" }, submit, extraButtons));
}

export function confirmDialog(title, text, label) {
  return new Promise((resolve) => {
    const dialog = h("dialog", { "aria-label": title, onclose: () => { dialog.remove(); resolve(dialog.returnValue === "yes"); } },
      h("div", { class: "stack" }, h("h2", {}, title), h("p", {}, text),
        h("div", { class: "buttons" },
          button(label, () => dialog.close("yes"), "danger"), button(t("common.cancel"), () => dialog.close(""), "quiet"))));
    document.body.append(dialog);
    dialog.showModal();
  });
}

export function promptDialog(title, fields, label, onsubmit) {
  const dialog = h("dialog", { "aria-label": title, onclose: () => dialog.remove() },
    h("div", { class: "stack" }, h("h2", {}, title),
      form(label, async (data) => { await onsubmit(data); dialog.close(); }, fields,
        button(t("common.cancel"), () => dialog.close(), "quiet"))));
  document.body.append(dialog);
  dialog.showModal();
}

export function copyField(label, text) {
  const input = h("input", { readonly: true, value: text, "aria-label": label, onfocus: (event) => event.target.select() });
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
    } catch { // without HTTPS there is no clipboard interface
      input.select();
      document.execCommand("copy");
    }
    toast(t("common.copied"));
  };
  return h("div", { class: "field" }, h("span", { class: "label" }, label),
    h("div", { class: "copy" }, input, button(t("common.copy"), copy, "quiet")));
}

const MAX_CELLS = 120;

// The segment strip shows at a glance which files are there.
export function segments(files, expected) {
  const shares = files.map((file) => Math.min(1, file.parts / file.parts_total));
  while (shares.length < expected) shares.push(0);
  const width = Math.ceil(shares.length / MAX_CELLS);
  const cells = [];
  for (let i = 0; i < shares.length; i += width) {
    const slice = shares.slice(i, i + width);
    const share = slice.reduce((a, b) => a + b, 0) / slice.length;
    const cell = h("i", { class: share < 1 ? "partial" : "" });
    cell.style.setProperty("--filled", share);
    cells.push(cell);
  }
  const complete = shares.filter((share) => share === 1).length;
  return h("div", { class: "segments", role: "img", "aria-label": t("release.segments", { complete, total: shares.length }) }, cells);
}

export function progress(share) {
  const fill = h("i");
  fill.style.width = `${Math.min(100, share * 100)}%`;
  return h("div", { class: "progress", role: "progressbar", "aria-valuenow": Math.round(share * 100), "aria-valuemin": "0", "aria-valuemax": "100" }, fill);
}

export const languagePicker = () => field({
  label: t("language.label"), name: "language", options: [["", t("language.automatic")], ...Object.entries(LANGUAGES)],
  value: picked, onchange: (event) => pick(event.target.value),
});

export const loading = (view) => replace(view, h("p", { class: "hint" }, t("common.loading")));
