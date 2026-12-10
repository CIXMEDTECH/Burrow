import { Check, Copy, Search, X } from "lucide-react";
import { forwardRef, useId, useLayoutEffect, useRef, useState, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes } from "react";
import { PRESS, useSpring } from "@/lib/spring";
import { Button } from "./Button";
import { cn } from "./cn";

// ---- Switch ----

export function Switch({ checked, onChange, label, disabled, size = "md" }: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  disabled?: boolean;
  size?: "sm" | "md";
}) {
  // Track heights 22 / 28 (UI.md 2.1).
  const h = size === "sm" ? 22 : 28;
  const w = size === "sm" ? 38 : 48;
  const pad = 2;
  const knob = h - pad * 2;
  const x = useSpring(checked ? w - knob - pad * 2 : 0, PRESS);
  const [pressed, setPressed] = useState(false);
  const stretch = useSpring(pressed ? 4 : 0, PRESS);
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      onPointerDown={() => setPressed(true)}
      onPointerUp={() => setPressed(false)}
      onPointerLeave={() => setPressed(false)}
      className={cn("relative shrink-0 rounded-full transition-colors duration-200 disabled:opacity-45", checked ? "bg-accent" : "bg-[rgb(120_120_128/0.28)]")}
      style={{ width: w, height: h }}
    >
      <span
        className="absolute rounded-full bg-white shadow-[0_2px_6px_rgb(0_0_0/0.18),0_0_0_0.5px_rgb(0_0_0/0.04)]"
        style={{ top: pad, left: pad + (checked ? x - stretch : x), width: knob + stretch, height: knob }}
      />
    </button>
  );
}

// ---- Segmented control ----

export function Segmented<T extends string>({ value, options, onChange, size = "md", label }: {
  value: T;
  options: { value: T; label: ReactNode }[];
  onChange: (v: T) => void;
  size?: "sm" | "md";
  label: string;
}) {
  const refs = useRef<Record<string, HTMLButtonElement | null>>({});
  const [box, setBox] = useState({ left: 0, width: 0 });
  useLayoutEffect(() => {
    const el = refs.current[value];
    if (el) setBox({ left: el.offsetLeft, width: el.offsetWidth });
  }, [value, options.length]);
  const left = useSpring(box.left, PRESS);
  const width = useSpring(box.width, PRESS);
  return (
    <div role="tablist" aria-label={label} className={cn("glass-tinted relative inline-flex rounded-[12px] p-[3px]", size === "sm" ? "h-8" : "h-10")}>
      <span
        aria-hidden
        className="absolute top-[3px] bottom-[3px] rounded-[9px] bg-white shadow-[0_1px_3px_rgb(0_0_0/0.12),0_0_0_0.5px_rgb(0_0_0/0.04)]"
        style={{ left, width }}
      />
      {options.map((o) => (
        <button
          key={o.value}
          ref={(el) => {
            refs.current[o.value] = el;
          }}
          role="tab"
          type="button"
          aria-selected={o.value === value}
          onClick={() => onChange(o.value)}
          className={cn(
            "relative z-[1] rounded-[9px] px-3.5 text-[13px] font-medium transition-colors",
            o.value === value ? "text-label" : "text-label-2 hover:text-label",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

// ---- Text field ----

type FieldProps = InputHTMLAttributes<HTMLInputElement> & {
  label?: string;
  hint?: ReactNode;
  error?: string;
  suffix?: ReactNode;
  inputSize?: "md" | "lg";
};

export const TextField = forwardRef<HTMLInputElement, FieldProps>(function TextField(
  { label, hint, error, suffix, inputSize = "md", className, id, ...rest },
  ref,
) {
  const auto = useId();
  const fid = id ?? auto;
  return (
    <div className={cn("flex flex-col gap-1.5", className)}>
      {label && (
        <label htmlFor={fid} className="text-[13px] font-medium text-label-2">
          {label}
        </label>
      )}
      <div
        className={cn(
          "flex items-center rounded-[12px] border bg-white transition-[border-color,box-shadow]",
          "focus-within:border-accent focus-within:shadow-[0_0_0_3px_rgb(50_145_255/0.2)]",
          error ? "border-critical" : "border-[#d8d8de]",
          inputSize === "lg" ? "h-12" : "h-10",
        )}
      >
        <input
          ref={ref}
          id={fid}
          aria-invalid={!!error}
          className="h-full min-w-0 flex-1 rounded-[12px] bg-transparent px-3 text-[15px] text-label outline-none placeholder:text-label-3"
          {...rest}
        />
        {suffix && <span className="pr-3 text-[15px] text-label-2">{suffix}</span>}
      </div>
      {error ? <p className="text-[13px] text-critical-text">{error}</p> : hint ? <p className="text-[13px] text-label-2">{hint}</p> : null}
    </div>
  );
});

// ---- Search field (48px, UI.md 2.1) ----

export function SearchField({ value, onChange, placeholder = "搜索", className }: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  className?: string;
}) {
  return (
    <div className={cn("glass-tinted flex h-12 items-center gap-2 rounded-full px-4", className)}>
      <Search size={18} className="shrink-0 text-label-2" aria-hidden />
      <input
        type="search"
        aria-label={placeholder}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
        className="h-full min-w-0 flex-1 bg-transparent text-[15px] outline-none placeholder:text-label-3 [&::-webkit-search-cancel-button]:hidden"
      />
      {value && (
        <button type="button" aria-label="清空" onClick={() => onChange("")} className="grid h-7 w-7 place-items-center rounded-full bg-black/[0.06] text-label-2">
          <X size={14} />
        </button>
      )}
    </div>
  );
}

// ---- Select (native for accessibility) ----

export function Select({ label, className, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement> & { label?: string }) {
  const id = useId();
  return (
    <div className={cn("flex flex-col gap-1.5", className)}>
      {label && (
        <label htmlFor={id} className="text-[13px] font-medium text-label-2">
          {label}
        </label>
      )}
      <select
        id={id}
        className="h-10 appearance-none rounded-[12px] border border-[#d8d8de] bg-white bg-[length:16px] bg-[right_12px_center] bg-no-repeat px-3 pr-9 text-[15px] text-label outline-none focus:border-accent focus:shadow-[0_0_0_3px_rgb(50_145_255/0.2)]"
        style={{ backgroundImage: "url(\"data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='%235c5c62' stroke-width='2'%3E%3Cpath d='m6 9 6 6 6-6'/%3E%3C/svg%3E\")" }}
        {...rest}
      >
        {children}
      </select>
    </div>
  );
}

// ---- Copy button ----

export function CopyButton({ text, label = "复制" }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <Button
      size="sm"
      variant="glass"
      aria-label={`${label}：${text}`}
      icon={done ? <Check size={14} className="text-good" /> : <Copy size={14} />}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
        } catch {
          const ta = document.createElement("textarea");
          ta.value = text;
          document.body.appendChild(ta);
          ta.select();
          document.execCommand("copy");
          ta.remove();
        }
        setDone(true);
        setTimeout(() => setDone(false), 1500);
      }}
    >
      {done ? "已复制" : label}
    </Button>
  );
}
