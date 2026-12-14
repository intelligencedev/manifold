// The tab button owns selection. Move focus with it so repeated arrows and
// the next Tab operate from the newly selected panel.
export function navigateTabs(event: KeyboardEvent) {
  if (
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.shiftKey ||
    event.defaultPrevented
  )
    return;
  const list = event.currentTarget;
  const tab = event.target;
  if (!(list instanceof HTMLElement) || !(tab instanceof HTMLButtonElement))
    return;
  const tabs = Array.from(
    list.querySelectorAll<HTMLButtonElement>(
      ':scope > button[role="tab"]:enabled',
    ),
  );
  const index = tabs.indexOf(tab);
  if (index < 0) return;
  let next: number;
  switch (event.key) {
    case "Home":
      next = 0;
      break;
    case "End":
      next = tabs.length - 1;
      break;
    case "ArrowLeft":
      next = (index + tabs.length - 1) % tabs.length;
      break;
    case "ArrowRight":
      next = (index + 1) % tabs.length;
      break;
    default:
      return;
  }
  event.preventDefault();
  tabs[next].focus();
  tabs[next].click();
}
