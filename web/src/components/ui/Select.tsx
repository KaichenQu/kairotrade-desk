import {
  Children,
  forwardRef,
  isValidElement,
  useId,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type CSSProperties,
  type ReactNode,
} from "react";
import * as Primitive from "@radix-ui/react-select";
import { Check, ChevronDown, ChevronUp } from "lucide-react";
import { useOverlayActive } from "./OverlayPresence";
import "../../styles/select.css";

interface SelectOptionProps {
  value?: string;
  disabled?: boolean;
  children: ReactNode;
}
export function SelectOption(_props: SelectOptionProps) {
  return null;
}
interface SelectProps
  extends Omit<
    ButtonHTMLAttributes<HTMLButtonElement>,
    "value" | "defaultValue" | "onChange" | "children"
  > {
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  name?: string;
  required?: boolean;
  placeholder?: string;
  children: ReactNode;
}

export const Select = forwardRef<HTMLButtonElement, SelectProps>(
  function Select(
    {
      value,
      defaultValue,
      onValueChange,
      name,
      required,
      disabled,
      form,
      children,
      className,
      placeholder,
      ...props
    },
    forwardedRef,
  ) {
    const [open, setOpen] = useState(false);
    const overlayActive = useOverlayActive();
    useEffect(() => {
      if (!overlayActive) setOpen(false);
    }, [overlayActive]);
    const [geometry, setGeometry] = useState({ offset: 0, padding: 0 });
    const [container, setContainer] = useState<HTMLElement | undefined>();
    const trigger = useRef<HTMLButtonElement | null>(null);
    const popup = useRef<HTMLDivElement>(null);
    const leaving = useRef<HTMLElement | null>(null);
    const tabDirection = useRef<number | null>(null);
    const id = useId();
    const [invalid, setInvalid] = useState(false);
    useEffect(() => {
      const validate = (event: Event) => {
        if (
          !(event.target instanceof HTMLSelectElement) ||
          event.target.previousElementSibling !== trigger.current
        )
          return;
        event.preventDefault();
        setInvalid(true);
        trigger.current?.focus();
      };
      document.addEventListener("invalid", validate, true);
      return () => {
        document.removeEventListener("invalid", validate, true);
        leaving.current?.remove();
      };
    }, []);
    const options = Children.toArray(children).filter(
      isValidElement<SelectOptionProps>,
    );
    function changeOpen(next: boolean) {
      if (next && trigger.current) {
        const style = getComputedStyle(trigger.current);
        setGeometry({
          offset: parseFloat(style.getPropertyValue('--select-offset')),
          padding: parseFloat(style.getPropertyValue('--space-3')),
        });
        setContainer(
          trigger.current?.closest<HTMLElement>('dialog, [role="dialog"]') ||
            undefined,
        );
      }
      leaving.current?.remove();
      leaving.current = null;
      if (!next && popup.current?.isConnected && matchMedia('(prefers-reduced-motion: no-preference)').matches) {
        const content = popup.current;
        const positioner = content.parentElement!;
        // Radix keeps its modal side effects mounted during a CSS exit. Animate an inert
        // copy so Radix can release scroll, outside interaction and focus immediately.
        const shell = positioner.cloneNode(false) as HTMLElement;
        const copy = content.cloneNode(true) as HTMLElement;
        const style = getComputedStyle(content);
        copy.style.setProperty('--select-leave-opacity', style.opacity);
        copy.style.setProperty('--select-leave-translate', style.translate);
        copy.style.setProperty('--select-leave-scale', style.scale);
        copy.removeAttribute('id');
        copy.removeAttribute('data-app-select-content');
        copy.querySelectorAll('[id]').forEach(node => node.removeAttribute('id'));
        copy.dataset.leaving = '';
        shell.setAttribute('aria-hidden', 'true');
        shell.inert = true;
        shell.style.pointerEvents = 'none';
        shell.append(copy);
        positioner.after(shell);
        const viewport = content.querySelector('.app-select-viewport');
        if (viewport) copy.querySelector('.app-select-viewport')!.scrollTop = viewport.scrollTop;
        leaving.current = shell;
        const remove = () => {
          shell.remove();
          if (leaving.current === shell) leaving.current = null;
        };
        const animation = copy.getAnimations()[0];
        if (animation) void animation.finished.then(remove, remove);
        else remove();
      }
      setOpen(next);
    }
    useLayoutEffect(() => {
      if (!open || !overlayActive) return;
      // Radix defers its document listener. A mouse press can reach a newly focused menu before that listener attaches.
      let fallback: number | undefined;
      const firstPress = (event: PointerEvent) => {
        const content = popup.current;
        if (!content || event.pointerType !== "mouse" || event.button !== 0 || event.composedPath().includes(content)) return;
        fallback = window.setTimeout(() => {
          if (popup.current === content && content.isConnected) changeOpen(false);
        }, 0);
      };
      document.addEventListener("pointerdown", firstPress, { capture: true, once: true });
      return () => {
        document.removeEventListener("pointerdown", firstPress, true);
        window.clearTimeout(fallback);
      };
    }, [open, overlayActive]);
    return (
      <Primitive.Root
        value={value}
        defaultValue={defaultValue}
        onValueChange={(next) => {
          setInvalid(false);
          onValueChange?.(next);
        }}
        open={open && overlayActive}
        onOpenChange={changeOpen}
        disabled={disabled}
        name={name}
        required={required}
        form={form}
      >
        <Primitive.Trigger
          {...props}
          id={props.id || id}
          ref={(element) => {
            trigger.current = element;
            if (typeof forwardedRef === "function") forwardedRef(element);
            else if (forwardedRef) forwardedRef.current = element;
          }}
          className={`app-select-trigger ${className || ""}`}
          data-app-select=""
          aria-required={required || undefined}
          aria-invalid={props["aria-invalid"] || invalid || undefined}
        >
          <Primitive.Value placeholder={placeholder} />
          <Primitive.Icon asChild>
            <ChevronDown size={15} aria-hidden="true" />
          </Primitive.Icon>
        </Primitive.Trigger>
        <Primitive.Portal container={container}>
          <Primitive.Content
            ref={popup}
            className="app-select-content"
            data-app-select-content=""
            position="popper"
            sideOffset={geometry.offset}
            collisionPadding={geometry.padding}
            collisionBoundary={container}
            onEscapeKeyDown={(event) => {
              event.preventDefault();
              event.stopPropagation();
              changeOpen(false);
            }}
            onKeyDown={(event) => {
              if (event.key !== "Tab") return;
              event.preventDefault();
              event.stopPropagation();
              tabDirection.current = event.shiftKey ? -1 : 1;
              changeOpen(false);
            }}
            onCloseAutoFocus={(event) => {
              const direction = tabDirection.current;
              if (direction === null) return;
              event.preventDefault();
              tabDirection.current = null;
              const scope = container || document.body;
              const items = [
                ...scope.querySelectorAll<HTMLElement>(
                  'button:not(:disabled),a[href],input:not(:disabled),textarea:not(:disabled),[tabindex]:not([tabindex="-1"])',
                ),
              ].filter(
                (item) =>
                  item.tabIndex >= 0 &&
                  item.getClientRects().length > 0 &&
                  !item.closest("[data-app-select-content], [inert]") &&
                  item.getAttribute("aria-hidden") !== "true",
              );
              const index = items.indexOf(trigger.current!);
              const next = index + direction;
              const target = container
                ? items[(next + items.length) % items.length]
                : items[next];
              target?.focus();
            }}
          >
            <Primitive.ScrollUpButton className="app-select-scroll">
              <ChevronUp size={15} />
            </Primitive.ScrollUpButton>
            <Primitive.Viewport className="app-select-viewport">
              {options.map((option, index) => {
                const optionValue =
                  option.props.value ?? String(option.props.children);
                return (
                  <Primitive.Item
                    className="app-select-option"
                    key={optionValue}
                    value={optionValue}
                    disabled={option.props.disabled}
                    data-value={optionValue}
                    style={{ '--select-item-i': Math.min(index, 6) } as CSSProperties}
                  >
                    <Primitive.ItemText>
                      {option.props.children}
                    </Primitive.ItemText>
                    <Primitive.ItemIndicator className="app-select-check">
                      <Check size={15} />
                    </Primitive.ItemIndicator>
                  </Primitive.Item>
                );
              })}
            </Primitive.Viewport>
            <Primitive.ScrollDownButton className="app-select-scroll">
              <ChevronDown size={15} />
            </Primitive.ScrollDownButton>
          </Primitive.Content>
        </Primitive.Portal>
      </Primitive.Root>
    );
  },
);
