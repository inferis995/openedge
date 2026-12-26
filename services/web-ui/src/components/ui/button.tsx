import * as React from "react"
/* eslint-disable react-refresh/only-export-components -- shadcn: variants live with the component */
import { Slot } from "@radix-ui/react-slot"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/utils"

const buttonVariants = cva(
    "inline-flex items-center justify-center whitespace-nowrap rounded-md gap-2 text-sm font-medium ring-offset-background transition-colors [&_svg]:shrink-0 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:pointer-events-none disabled:opacity-50 max-sm:min-h-10",
    {
        variants: {
            variant: {
                default: "bg-primary text-primary-foreground hover:bg-primary/88 active:bg-primary/80",
                destructive:
                    "bg-destructive text-destructive-foreground hover:bg-destructive/88 active:bg-destructive/80",
                outline:
                    "border border-input/80 bg-card text-foreground hover:bg-accent active:bg-secondary",
                secondary:
                    "bg-secondary text-secondary-foreground hover:bg-accent",
                ghost: "text-foreground hover:bg-accent",
                link: "text-primary underline-offset-4 hover:underline",
            },
            size: {
                default: "h-9 px-3.5 py-2",
                sm: "h-8 px-3",
                lg: "h-10 px-5 text-base",
                icon: "h-9 w-9 max-sm:min-w-10",
            },
        },
        defaultVariants: {
            variant: "default",
            size: "default",
        },
    }
)

export interface ButtonProps
    extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
    asChild?: boolean
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
    ({ className, variant, size, asChild = false, ...props }, ref) => {
        const Comp = asChild ? Slot : "button"
        return (
            <Comp
                className={cn(buttonVariants({ variant, size, className }))}
                ref={ref}
                {...props}
            />
        )
    }
)
Button.displayName = "Button"

export { Button, buttonVariants }
