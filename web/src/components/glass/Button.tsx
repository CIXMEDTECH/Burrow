import { forwardRef, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";
import { HOVER_X, HOVER_Y, PRESS, useSpring } from "@/lib/spring";
import { cn } from "./cn";
import { Spinner } from "./Feedback";

export type Size = "sm" | "md" | "lg";
export type Variant = "primary" | "glass" | "plain" | "destructive";

const heights: Record<Size, string> = {
  sm: "h-8 px-3 text-[13px] rounded-[10px] gap-1.5",
  md: "h-10 px-4 text-[15px] rounded-[12px] gap-2",
  lg: "h-12 px-5 text-[17px] rounded-[14px] gap-2",
};

const variants: Record<Variant, string> = {
  // #3291FF with white text is 3.17:1, so labels are semibold (UI.md 2.3).
  primary: "bg-accent text-white font-semibold shadow-[inset_0_1px_0_rgb(255_255_255/0.35),0_1px_2px_rgb(0_0_0/0.12),0_6px_16px_rgb(50_145_255/0.28)]",
  glass: "glass-tinted text-label font-medium",
  plain: "bg-transparent text-accent-strong font-medium hover:bg-black/[0.04]",
  destructive: "bg-critical text-white font-semibold shadow-[inset_0_1px_0_rgb(255_255_255/0.3),0_1px_2px_rgb(0_0_0/0.12)]",
};

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  size?: Size;
  variant?: Variant;
  loading?: boolean;
  icon?: ReactNode;
  /** Square icon-only button; give it an aria-label. */
  iconOnly?: boolean;
};

/**
 * Button with the spring feedback from UI.md: press ω=16 ζ=0.6, hover
 * follows the pointer slightly (X ω=17 ζ=0.42, Y ω=12 ζ=0.34).
 */
export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { size = "md", variant = "glass", loading, icon, iconOnly, className, children, disabled, onPointerDown, onPointerUp, onPointerLeave, onPointerMove, ...rest },
  ref,
) {
  const [pressed, setPressed] = useState(false);
  const [offset, setOffset] = useState({ x: 0, y: 0 });
  const box = useRef<HTMLButtonElement | null>(null);
  const scale = useSpring(pressed ? 0.955 : 1, PRESS);
  const dx = useSpring(offset.x, HOVER_X);
  const dy = useSpring(offset.y, HOVER_Y);
  const inactive = disabled || loading;
  const square = iconOnly ? { sm: "w-8 !px-0", md: "w-10 !px-0", lg: "w-12 !px-0" }[size] : "";

  return (
    <button
      ref={(el) => {
        box.current = el;
        if (typeof ref === "function") ref(el);
        else if (ref) ref.current = el;
      }}
      disabled={inactive}
      className={cn(
        "relative inline-flex select-none items-center justify-center whitespace-nowrap transition-[background-color,opacity,box-shadow] duration-150",
        "disabled:cursor-not-allowed disabled:opacity-45",
        heights[size],
        variants[variant],
        square,
        className,
      )}
      style={{ transform: `translate3d(${dx}px, ${dy}px, 0) scale(${scale})` }}
      onPointerDown={(e) => {
        if (!inactive) setPressed(true);
        onPointerDown?.(e);
      }}
      onPointerUp={(e) => {
        setPressed(false);
        onPointerUp?.(e);
      }}
      onPointerLeave={(e) => {
        setPressed(false);
        setOffset({ x: 0, y: 0 });
        onPointerLeave?.(e);
      }}
      onPointerMove={(e) => {
        if (!inactive && e.pointerType === "mouse" && box.current) {
          const r = box.current.getBoundingClientRect();
          const nx = (e.clientX - r.left) / r.width - 0.5;
          const ny = (e.clientY - r.top) / r.height - 0.5;
          setOffset({ x: nx * 3, y: ny * 2 });
        }
        onPointerMove?.(e);
      }}
      {...rest}
    >
      {loading ? <Spinner className={variant === "primary" || variant === "destructive" ? "text-white" : ""} /> : icon}
      {children}
    </button>
  );
});
