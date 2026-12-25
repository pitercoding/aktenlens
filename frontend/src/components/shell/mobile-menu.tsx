"use client";

import { Menu, X } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";

// The drawer of small screens. A native <dialog> keeps the focus inside it and
// closes with Escape.
export function MobileMenu({ children }: { children: ReactNode }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);

  function show() {
    setOpen(true);
    dialog.current?.showModal();
  }

  function close() {
    dialog.current?.close();
  }

  return (
    <>
      <button type="button" onClick={show} aria-label="Open menu" className="rounded-lg p-2 hover:bg-cream">
        <Menu aria-hidden="true" className="size-6" />
      </button>

      <dialog
        ref={dialog}
        aria-label="Menu"
        onClose={() => setOpen(false)}
        // Closes on a choice (a link) and on a click on the dimmed area, which
        // reaches the dialog itself.
        onClick={(event) => {
          const target = event.target as Element;
          if (target === event.currentTarget || target.closest("a")) close();
        }}
        className="m-0 h-dvh max-h-none w-64 bg-linen text-graphite backdrop:bg-graphite/40"
      >
        {open && (
          <div className="flex h-full flex-col gap-6 p-4">
            <button
              type="button"
              onClick={close}
              aria-label="Close menu"
              className="self-end rounded-lg p-2 hover:bg-cream"
            >
              <X aria-hidden="true" className="size-5" />
            </button>
            {children}
          </div>
        )}
      </dialog>
    </>
  );
}
