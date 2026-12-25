import type { ComponentProps } from "react";
import { Spinner } from "./spinner";

const variants = {
  primary: "bg-terracotta hover:brightness-105",
  secondary: "border border-graphite hover:bg-linen",
  danger: "bg-brick text-white hover:brightness-110",
};

type Props = ComponentProps<"button"> & {
  variant?: keyof typeof variants;
  /** Disables the button and shows a spinner, so a form is not sent twice. */
  pending?: boolean;
};

export function Button({ variant = "primary", pending = false, disabled, className = "", children, ...props }: Props) {
  return (
    <button
      {...props}
      disabled={disabled || pending}
      className={`inline-flex items-center justify-center gap-2 rounded-lg px-5 py-3 font-medium disabled:cursor-not-allowed disabled:opacity-60 ${variants[variant]} ${className}`}
    >
      {pending && <Spinner />}
      {children}
    </button>
  );
}
