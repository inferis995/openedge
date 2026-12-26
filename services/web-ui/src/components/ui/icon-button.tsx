import { forwardRef } from 'react';
import type { IconType } from '@/components/icons';
import { Button, type ButtonProps } from '@/components/ui/button';
import { cn } from '@/lib/utils';

/**
 * A button that is only an icon. It cannot be written without its name: the
 * same words are the tooltip and what a screen reader says.
 */
export const IconButton = forwardRef<HTMLButtonElement, Omit<ButtonProps, 'size' | 'children' | 'asChild'> & {
    icon: IconType;
    label: string;
    /** 'sm' in table rows and headers of small panels. */
    size?: 'md' | 'sm';
    spin?: boolean;
}>(({ icon: Icon, label, size = 'md', variant = 'ghost', spin, className, ...props }, ref) => (
    <Button ref={ref} type="button" size="icon" variant={variant} title={label} aria-label={label} data-slot="icon-button"
        className={cn(size === 'sm' && 'size-8', className)} {...props}>
        <Icon size={size === 'sm' ? 16 : 18} className={spin ? 'animate-spin' : undefined} />
    </Button>
));
IconButton.displayName = 'IconButton';
