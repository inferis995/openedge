import * as React from "react"
/* eslint-disable react-refresh/only-export-components -- shadcn: variants live with the component */
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/utils"

const badgeVariants = cva(
    "inline-flex items-center gap-1 whitespace-nowrap rounded-sm border px-1.5 py-px text-xs font-medium [&_svg]:size-3.5 [&_svg]:shrink-0",
    {
        variants: {
            variant: {
                default:
                    "border-transparent bg-primary text-primary-foreground",
                secondary:
                    "border-transparent bg-secondary text-secondary-foreground",
                destructive:
                    "border-transparent bg-destructive text-destructive-foreground",
                outline: "border-input text-foreground",
                // Status tones, soft: a table full of states stays readable,
                // and the one in alarm still stands out.
                success:
                    "border-status-good/35 bg-status-good/10 text-status-good",
                warning:
                    "border-status-warning/35 bg-status-warning/10 text-status-warning",
                alarm:
                    "border-status-critical/35 bg-status-critical/10 text-status-critical",
                info:
                    "border-status-info/35 bg-status-info/10 text-status-info",
                muted:
                    "border-transparent bg-muted text-muted-foreground",
            },
        },
        defaultVariants: {
            variant: "default",
        },
    }
)

export interface BadgeProps
    extends React.HTMLAttributes<HTMLDivElement>,
    VariantProps<typeof badgeVariants> { }

function Badge({ className, variant, ...props }: BadgeProps) {
    return (
        <div className={cn(badgeVariants({ variant }), className)} {...props} />
    )
}

export { Badge, badgeVariants }
