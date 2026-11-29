import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// jsdom does not implement scrolling.
window.scrollTo = () => undefined;

afterEach(cleanup);

// jsdom has no modal dialogs: these open and close one, move the focus and
// give it back.
let opener: Element | null = null;
HTMLDialogElement.prototype.showModal = function showModal() {
  opener = document.activeElement;
  this.open = true;
  this.querySelector("input")?.focus();
};
HTMLDialogElement.prototype.close = function close() {
  if (this.open) {
    this.open = false;
    (opener as HTMLElement | null)?.focus();
    this.dispatchEvent(new Event("close"));
  }
};
