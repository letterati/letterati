"use client"
import {
  useId,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type TextareaHTMLAttributes,
} from "react"
import { cx } from "./cx"
import { useWords } from "./Lang"

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: "primary" | "secondary" | "quiet" | /** only inside Request */ "waiting"
}
/** The label is the action itself: 'Send it', not 'Confirm'. */
export function Button({
  variant = "primary",
  type = "button",
  className,
  children,
  ...rest
}: ButtonProps) {
  return (
    <button
      type={type}
      className={cx("lt-button", `lt-button--${variant}`, "ui-strong", className)}
      {...rest}
    >
      {children}
    </button>
  )
}

interface FieldOwn {
  label: string
  hint?: string
  /** says what is wrong and how to put it right */ error?: string
  id?: string
  className?: string
}
export type FieldProps = FieldOwn &
  (
    | ({ multiline?: false } & Omit<InputHTMLAttributes<HTMLInputElement>, keyof FieldOwn>)
    | ({ multiline: true } & Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, keyof FieldOwn>)
  )
export function Field({ label, hint, error, id, className, ...rest }: FieldProps) {
  const auto = useId(),
    fid = id || auto,
    shared = {
      id: fid,
      className: "ui",
      "aria-invalid": error ? true : undefined,
      "aria-describedby": hint || error ? `${fid}h` : undefined,
    }
  const control = () => {
    if (rest.multiline) {
      const { multiline: _, ...area } = rest
      return <textarea {...shared} {...area} />
    }
    const { multiline: _, ...input } = rest
    return <input {...shared} {...input} />
  }
  return (
    <div className={cx("lt-field", error && "lt-field--error", className)}>
      <label className="label" htmlFor={fid}>
        {label}
      </label>
      {control()}
      {(hint || error) && (
        <p id={`${fid}h`} className="lt-field-hint label">
          {error || hint}
        </p>
      )}
    </div>
  )
}

export interface SwitchProps {
  label: string
  detail?: string
  checked?: boolean
  defaultChecked?: boolean
  disabled?: boolean
  onChange?(checked: boolean): void
}
export function Switch({
  checked,
  defaultChecked = false,
  onChange,
  label,
  detail,
  disabled,
}: SwitchProps) {
  const w = useWords(),
    [own, set] = useState(defaultChecked),
    on = checked ?? own
  return (
    <label className={cx("lt-switch", disabled && "lt-switch--disabled")}>
      <span className="lt-switch-text">
        <span className="ui">{label}</span>
        {detail && <span className="lt-switch-detail label">{detail}</span>}
      </span>
      <input
        type="checkbox"
        // oxlint-disable-next-line jsx-a11y/role-has-required-aria-props -- a checkbox tells its state itself
        role="switch"
        checked={on}
        disabled={disabled}
        onChange={(e) => {
          set(e.target.checked)
          onChange?.(e.target.checked)
        }}
      />
      <span className="lt-switch-track" aria-hidden="true">
        <span className="lt-switch-word caption">{on ? w.on : w.off}</span>
      </span>
    </label>
  )
}
