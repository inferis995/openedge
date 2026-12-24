import { cn } from '@/lib/utils';

/**
 * The mark: an O open on its edge, with the bar of the E going out through
 * the opening. The inside of the plant, and the one line that leaves it.
 */
export function LogoMark({ className }: { className?: string }) {
    return (
        <svg viewBox="0 0 32 32" className={cn('size-7 shrink-0', className)} fill="none" stroke="currentColor" strokeWidth="4.5" aria-hidden focusable="false">
            <path d="M23.6 7.4A11.5 11.5 0 1 0 23.6 24.6" />
            <path d="M12.5 16H30" />
        </svg>
    );
}

/** Mark and name, for the menu, the sign-in page and the printed reports. */
export function Logo({ className, markClassName }: { className?: string; markClassName?: string }) {
    return (
        <span className={cn('inline-flex items-center gap-2.5 text-xl font-semibold leading-none', className)}>
            <LogoMark className={markClassName} />
            OpenEdge
        </span>
    );
}
