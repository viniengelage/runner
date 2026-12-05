export function BrandMark({ size = 24 }: { size?: number }) {
  return (
    <span
      className="inline-flex items-center justify-center rounded-md bg-[#6d28d9] text-white"
      style={{ width: `${size}px`, height: `${size}px` }}
    >
      <svg width={size * 0.55} height={size * 0.55} viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M1 1l6 6-6 6M7.5 1l6 6-6 6" />
      </svg>
    </span>
  );
}
