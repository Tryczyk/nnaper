/**
 * Reusable accessible vertical drag-and-drop list reorder controller.
 * Supports pointer drag with ghost preview, auto-scroll, drop indicator, Escape cancel,
 * and ArrowUp / ArrowDown keyboard reordering on the handle.
 */
export function bindVerticalItemDrag({
  container,
  item,
  handle,
  itemSelector,
  handleSelector,
  scrollContainerSelector = null,
  ghostClass = 'route-point-ghost',
  draggingClass = 'route-point-row-dragging',
  bodyDraggingClass = 'route-dragging-active',
  indicatorClass = 'route-drop-indicator',
  allowRowDrag = false,
  rowIgnoreSelector = 'input, button, select, textarea, a',
  dragThresholdPx = 4,
  prepareGhost = null,
  onReorder
}) {
  if (!container || !item || !handle || typeof onReorder !== 'function') return;

  const getItems = () => Array.from(container.querySelectorAll(itemSelector));

  handle.addEventListener('keydown', (e) => {
    const items = getItems();
    const index = items.indexOf(item);
    if (index === -1) return;

    if (e.key === 'ArrowUp' && index > 0) {
      e.preventDefault();
      onReorder(index, index - 1);
      setTimeout(() => {
        const updatedItems = getItems();
        const moved = updatedItems[index - 1];
        const nextHandle = moved?.querySelector(handleSelector) || handle;
        nextHandle?.focus();
      }, 0);
    } else if (e.key === 'ArrowDown' && index < items.length - 1) {
      e.preventDefault();
      onReorder(index, index + 1);
      setTimeout(() => {
        const updatedItems = getItems();
        const moved = updatedItems[index + 1];
        const nextHandle = moved?.querySelector(handleSelector) || handle;
        nextHandle?.focus();
      }, 0);
    }
  });

  function onPointerStart(e) {
    if (e.button !== 0) return;

    const items = getItems();
    const fromIndex = items.indexOf(item);
    if (fromIndex === -1 || items.length <= 1) return;

    const itemRect = item.getBoundingClientRect();
    const startX = e.clientX;
    const startY = e.clientY;
    const offsetY = e.clientY - itemRect.top;
    let currentDropSlot = fromIndex;
    let isCanceled = false;
    let isDraggingActive = false;
    let ghost = null;
    let dropIndicator = null;

    function updateDropIndicator() {
      if (!dropIndicator) return;
      const curItems = getItems();
      if (!curItems.length) return;
      const containerRect = container.getBoundingClientRect();
      if (currentDropSlot < curItems.length) {
        const targetRect = curItems[currentDropSlot].getBoundingClientRect();
        dropIndicator.style.top = `${targetRect.top - containerRect.top - 2}px`;
      } else {
        const targetRect = curItems[curItems.length - 1].getBoundingClientRect();
        dropIndicator.style.top = `${targetRect.bottom - containerRect.top + 2}px`;
      }
    }

    function initDragVisuals() {
      if (isDraggingActive) return;
      isDraggingActive = true;
      try {
        if (handle.setPointerCapture) handle.setPointerCapture(e.pointerId);
      } catch {}

      ghost = item.cloneNode(true);
      ghost.classList.add(...ghostClass.split(' ').filter(Boolean));
      if (typeof prepareGhost === 'function') {
        prepareGhost(item, ghost);
      }
      ghost.style.position = 'fixed';
      ghost.style.left = `${itemRect.left}px`;
      ghost.style.top = `${itemRect.top}px`;
      ghost.style.width = `${itemRect.width}px`;
      ghost.style.height = `${itemRect.height}px`;
      ghost.style.pointerEvents = 'none';
      document.body.appendChild(ghost);

      item.classList.add(draggingClass);
      handle.classList.add('is-dragging');
      document.body.classList.add(bodyDraggingClass);

      dropIndicator = container.querySelector(`.${indicatorClass.split(' ')[0]}`);
      if (!dropIndicator) {
        dropIndicator = document.createElement('div');
        dropIndicator.className = indicatorClass;
        container.appendChild(dropIndicator);
      }
      dropIndicator.style.display = 'block';
      updateDropIndicator();
    }

    function onPointerMove(moveEvent) {
      if (moveEvent.pointerId !== e.pointerId) return;
      if (!isDraggingActive) {
        const dist = Math.hypot(moveEvent.clientX - startX, moveEvent.clientY - startY);
        if (dist < dragThresholdPx) return;
        initDragVisuals();
      }
      moveEvent.preventDefault();
      if (ghost) {
        ghost.style.top = `${moveEvent.clientY - offsetY}px`;
        ghost.style.left = `${itemRect.left}px`;
      }

      const scrollEl = scrollContainerSelector
        ? container.closest(scrollContainerSelector)
        : container.parentElement;
      if (scrollEl) {
        const sRect = scrollEl.getBoundingClientRect();
        if (moveEvent.clientY < sRect.top + 35) scrollEl.scrollTop -= 8;
        else if (moveEvent.clientY > sRect.bottom - 35) scrollEl.scrollTop += 8;
      }

      const curItems = getItems();
      let targetSlot = 0;
      for (let i = 0; i < curItems.length; i++) {
        const rRect = curItems[i].getBoundingClientRect();
        if (moveEvent.clientY > rRect.top + rRect.height / 2) {
          targetSlot = i + 1;
        }
      }
      currentDropSlot = targetSlot;
      updateDropIndicator();
    }

    function cleanup() {
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', onPointerUp);
      window.removeEventListener('pointercancel', onPointerCancel);
      try {
        if (handle.hasPointerCapture && handle.hasPointerCapture(e.pointerId)) {
          handle.releasePointerCapture(e.pointerId);
        }
      } catch {}
      if (ghost && ghost.parentNode) ghost.parentNode.removeChild(ghost);
      if (dropIndicator) dropIndicator.style.display = 'none';
      item.classList.remove(draggingClass);
      handle.classList.remove('is-dragging');
      document.body.classList.remove(bodyDraggingClass);
    }

    function onKeyDown(keyEvent) {
      if (keyEvent.key === 'Escape') {
        isCanceled = true;
        cleanup();
      }
    }

    function onPointerUp(upEvent) {
      if (upEvent.pointerId !== e.pointerId) return;
      const wasActive = isDraggingActive;
      cleanup();
      if (isCanceled || !wasActive) return;

      const curItems = getItems();
      let newIndex = currentDropSlot > fromIndex ? currentDropSlot - 1 : currentDropSlot;
      newIndex = Math.max(0, Math.min(curItems.length - 1, newIndex));
      if (newIndex !== fromIndex) {
        onReorder(fromIndex, newIndex);
      }
    }

    function onPointerCancel(cancelEvent) {
      if (cancelEvent.pointerId !== e.pointerId) return;
      isCanceled = true;
      cleanup();
    }

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('pointermove', onPointerMove, { passive: false });
    window.addEventListener('pointerup', onPointerUp);
    window.addEventListener('pointercancel', onPointerCancel);
  }

  handle.addEventListener('pointerdown', onPointerStart);
  if (allowRowDrag) {
    item.addEventListener('pointerdown', (e) => {
      if (e.target.closest(rowIgnoreSelector)) return;
      if (document.activeElement && document.activeElement.tagName === 'INPUT' && item.contains(document.activeElement)) return;
      onPointerStart(e);
    });
  }
}
