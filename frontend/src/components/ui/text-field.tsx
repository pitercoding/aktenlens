"use client";

import { Eye, EyeOff } from "lucide-react";
import { useId, useState, type ComponentProps } from "react";

type Props = Omit<ComponentProps<"input">, "id"> & {
  label: string;
  hint?: string;
  error?: string;
};

// TextField ties the label, the hint and the error to the input, so a screen
// reader announces them together. A password can be shown while it is typed.
export function TextField({ label, hint, error, ...props }: Props) {
  const id = useId();
  const noteId = `${id}-note`;
  const note = error ?? hint;
  const [visible, setVisible] = useState(false);
  const isPassword = props.type === "password";
  const Icon = visible ? EyeOff : Eye;

  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <div className="relative flex flex-col">
        <input
          {...props}
          // A shown password is text to the browser: it must not be corrected.
          {...(isPassword && { type: visible ? "text" : "password", autoCapitalize: "none", spellCheck: false })}
          id={id}
          aria-invalid={error ? true : undefined}
          aria-describedby={note ? noteId : undefined}
          className={`rounded-lg border border-graphite/30 bg-white px-3 py-2 aria-invalid:border-brick ${isPassword ? "pr-11" : ""}`}
        />
        {isPassword && (
          <button
            type="button"
            onClick={() => setVisible(!visible)}
            aria-label={visible ? "Hide password" : "Show password"}
            className="absolute inset-y-0 right-0 flex w-11 items-center justify-center rounded-lg text-graphite/70 hover:text-graphite"
          >
            <Icon aria-hidden="true" className="size-5" />
          </button>
        )}
      </div>
      {note && (
        <p id={noteId} className={`text-sm ${error ? "text-brick" : "text-graphite/70"}`}>
          {note}
        </p>
      )}
    </div>
  );
}
