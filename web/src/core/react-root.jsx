import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';

const roots = new WeakMap();

// Renders React into an element owned by the vanilla part of the app. Synchronous, because callers
// read the DOM right after rendering. Once used, only React may change the element's children.
export function renderInto(container, element) {
  if (!container) return;
  let root = roots.get(container);
  if (!root) {
    container.replaceChildren();
    root = createRoot(container);
    roots.set(container, root);
  }
  flushSync(() => root.render(element));
}
