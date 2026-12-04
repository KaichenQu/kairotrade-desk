export default function BrandMark({
  size = 34,
  className = '',
}: {
  size?: number;
  className?: string;
}) {
  return (
    <svg
      className={`brand-mark ${className}`}
      width={size}
      height={size}
      viewBox="0 0 40 40"
      fill="none"
      aria-hidden="true"
    >
      <circle className="brand-mark-tile" cx="20" cy="20" r="20" />
      <path className="brand-mark-bar" d="M15.5 19V29" strokeWidth="6" strokeLinecap="round" />
      <path className="brand-mark-bar brand-mark-bar-up" d="M24.5 11V21" strokeWidth="6" strokeLinecap="round" />
    </svg>
  );
}
