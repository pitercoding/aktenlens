import { useId, type ComponentProps } from "react";

type Props = Omit<ComponentProps<"input">, "id"> & {
  label: string;
  hint?: string;
  error?: string;
};

// TextField ties the label, the hint and the error to the input, so a screen
// reader announces them together.
export function TextField({ label, hint, error, ...props }: Props) {
  const id = useId();
  const noteId = `${id}-note`;
  const note = error ?? hint;

  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <input
        {...props}
        id={id}
        aria-invalid={error ? true : undefined}
        aria-describedby={note ? noteId : undefined}
        className="rounded-lg border border-graphite/30 bg-white px-3 py-2 aria-invalid:border-brick"
      />
      {note && (
        <p id={noteId} className={`text-sm ${error ? "text-brick" : "text-graphite/70"}`}>
          {note}
        </p>
      )}
    </div>
  );
}
