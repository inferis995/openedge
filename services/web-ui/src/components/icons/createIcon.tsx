import { forwardRef, type ForwardRefExoticComponent, type ReactNode, type RefAttributes, type SVGProps } from 'react';

export interface IconProps extends Omit<SVGProps<SVGSVGElement>, 'ref'> {
    /** Side in pixels. The sizes in use: 16 in text and controls, 20 in navigation, 24 and up on their own. */
    size?: number | string;
}

export type IconType = ForwardRefExoticComponent<IconProps & RefAttributes<SVGSVGElement>>;

/**
 * An icon component from its shapes. Drawn in the colour of the text around
 * it, and hidden from screen readers unless the caller names it: the label is
 * on the button, not on the drawing.
 */
export function icon(name: string, grid: number, shapes: ReactNode): IconType {
    const Component = forwardRef<SVGSVGElement, IconProps>(({ size = 16, ...props }, ref) => (
        <svg
            ref={ref}
            xmlns="http://www.w3.org/2000/svg"
            viewBox={`0 0 ${grid} ${grid}`}
            width={size}
            height={size}
            fill="currentColor"
            aria-hidden={props['aria-label'] || props['aria-labelledby'] || props.role ? undefined : true}
            focusable="false"
            {...props}
        >
            {shapes}
        </svg>
    ));
    Component.displayName = name;
    return Component;
}
