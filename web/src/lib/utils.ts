import { clsx } from 'clsx';

// No tailwind-merge: a call site that must beat a variant's base utility (rounded-lg) marks its own with the `!` suffix.
export const cn = clsx;
