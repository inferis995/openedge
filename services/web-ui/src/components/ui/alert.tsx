import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/utils"

/* eslint-disable react-refresh/only-export-components -- shadcn: variants live with the component */

/*
 * A message that belongs to the page or to a block of it: the icon says how
 * serious it is in the signal colour, the words stay dark so they can be read.
 * An icon goes first, as a direct child: it is placed and coloured here.
 */
const alertVariants = cva(
  "relative w-full rounded-lg border px-4 py-3 text-sm text-foreground [&>svg]:absolute [&>svg]:left-4 [&>svg]:top-3 [&>svg]:size-5 [&>svg~*]:pl-8",
  {
    variants: {
      variant: {
        default: "bg-card [&>svg]:text-muted-foreground",
        info: "border-status-info/35 bg-status-info/8 [&>svg]:text-status-info",
        success: "border-status-good/35 bg-status-good/8 [&>svg]:text-status-good",
        warning: "border-status-warning/40 bg-status-warning/10 [&>svg]:text-status-warning",
        destructive: "border-status-critical/40 bg-status-critical/8 [&>svg]:text-status-critical",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

const Alert = React.forwardRef<
  HTMLDivElement,
  React.HTMLAttributes<HTMLDivElement> & VariantProps<typeof alertVariants>
>(({ className, variant, ...props }, ref) => (
  <div
    ref={ref}
    role={variant === "destructive" || variant === "warning" ? "alert" : "status"}
    className={cn(alertVariants({ variant }), className)}
    {...props}
  />
))
Alert.displayName = "Alert"

const AlertTitle = React.forwardRef<
  HTMLParagraphElement,
  React.HTMLAttributes<HTMLHeadingElement>
>(({ className, ...props }, ref) => (
  <h5
    ref={ref}
    className={cn("font-semibold leading-5", className)}
    {...props}
  />
))
AlertTitle.displayName = "AlertTitle"

const AlertDescription = React.forwardRef<
  HTMLParagraphElement,
  React.HTMLAttributes<HTMLParagraphElement>
>(({ className, ...props }, ref) => (
  <div
    ref={ref}
    className={cn("text-sm", className)}
    {...props}
  />
))
AlertDescription.displayName = "AlertDescription"

export { Alert, AlertTitle, AlertDescription }
