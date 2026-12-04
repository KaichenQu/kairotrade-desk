import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '@/lib/utils';

const buttonVariants = cva('ui-button', {
  variants: {
    variant: { default: 'ui-button-default', outline: 'ui-button-outline', ghost: 'ui-button-ghost', danger: 'ui-button-danger' },
    size: { default: 'ui-button-md', sm: 'ui-button-sm', icon: 'ui-button-icon' },
  },
  defaultVariants: { variant: 'default', size: 'default' },
});

type ButtonProps = React.ComponentPropsWithoutRef<'button'> & VariantProps<typeof buttonVariants> & { 'data-mk'?: string };

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(function Button({ className, variant, size, disabled, children, 'data-mk': effects = 'ripple', ...props }, ref) {
  const busy = props['aria-busy'] === true || props['aria-busy'] === 'true';
  const names = effects.split(/\s+/);
  const motion = names.includes('tooltip') ? names.filter(name => name !== 'ripple').join(' ') : effects;
  return <button ref={ref} className={cn(buttonVariants({ variant, size }), className)} data-mk={motion} disabled={disabled || busy} {...props}>
    {busy && <span className="ui-spinner" aria-hidden="true" />}{children}
  </button>;
});

export { Button, buttonVariants };
