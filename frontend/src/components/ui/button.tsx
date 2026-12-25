import type { ComponentProps } from "react";
import { Spinner } from "./spinner";

type Props = ComponentProps<"button"> & {
  /** Disables the button and shows a spinner, so a form is not sent twice. */
  pending?: boolean;
};

export function Button({ pending = false, disabled, className = "", children, ...props }: Props) {
  return (
    <button
      {...props}
      disabled={disabled || pending}
      className={`inline-flex items-center justify-center gap-2 rounded-lg bg-terracotta px-5 py-3 font-medium hover:brightness-105 disabled:cursor-not-allowed disabled:opacity-60 ${className}`}
    >
      {pending && <Spinner />}
      {children}
    </button>
  );
}
