import * as React from "react"
import * as DialogPrimitive from "@radix-ui/react-dialog"
import { X } from "@/components/icons"
import i18n from "@/i18n"
import { cn } from "@/lib/utils"

const Dialog = DialogPrimitive.Root

const DialogTrigger = DialogPrimitive.Trigger

const DialogPortal = DialogPrimitive.Portal

const DialogClose = DialogPrimitive.Close

const DialogOverlay = React.forwardRef<
    React.ElementRef<typeof DialogPrimitive.Overlay>,
    React.ComponentPropsWithoutRef<typeof DialogPrimitive.Overlay>
>(({ className, ...props }, ref) => (
    <DialogPrimitive.Overlay
        ref={ref}
        className={cn(
            "fixed inset-0 z-50 bg-[rgb(12_18_21/0.55)] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0",
            className
        )}
        {...props}
    />
))
DialogOverlay.displayName = DialogPrimitive.Overlay.displayName

const origins = new WeakMap<Element, HTMLElement[]>()

/**
 * What to go back to when a dialog closes: what had the focus, and of a menu that is gone by then its button.
 * Of a dialog that took the place of another one, then, what the first was opened from.
 */
function openedFrom(el: Element | null): HTMLElement[] {
    const menu = el?.closest("[role=menu]")
    const from = menu ? document.getElementById(menu.getAttribute("aria-labelledby") ?? "") : el
    const before = el?.closest("[role=dialog]")
    return [...(from instanceof HTMLElement && from !== document.body ? [from] : []), ...((before && origins.get(before)) ?? [])]
}

/** It exists only while the dialog is open: its first render is the moment it opens. */
const Panel = React.forwardRef<
    React.ElementRef<typeof DialogPrimitive.Content>,
    React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content>
>(({ onOpenAutoFocus, onCloseAutoFocus, ...props }, ref) => {
    const [from] = React.useState(() => openedFrom(document.activeElement))
    return (
        <DialogPrimitive.Content
            ref={ref}
            onOpenAutoFocus={(e) => {
                if (e.currentTarget instanceof Element) origins.set(e.currentTarget, from)
                onOpenAutoFocus?.(e)
            }}
            onCloseAutoFocus={(e) => {
                onCloseAutoFocus?.(e)
                // Radix knows only a DialogTrigger, and these are opened by a state.
                const back = from.find((el) => el.isConnected)
                if (e.defaultPrevented || !back) return
                e.preventDefault()
                back.focus()
            }}
            {...props}
        />
    )
})
Panel.displayName = "DialogPanel"

const DialogContent = React.forwardRef<
    React.ElementRef<typeof DialogPrimitive.Content>,
    React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content>
>(({ className, children, ...props }, ref) => (
    <DialogPortal>
        <DialogOverlay />
        <Panel
            ref={ref}
            className={cn(
                "fixed left-[50%] top-[50%] z-50 grid w-[calc(100vw-2rem)] grid-cols-[minmax(0,1fr)] max-w-lg translate-x-[-50%] translate-y-[-50%] max-h-[90dvh] overflow-y-auto overscroll-contain gap-4 border bg-card p-6 text-card-foreground shadow-lg duration-150 data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 sm:rounded-lg max-sm:data-[state=open]:slide-in-from-bottom-8",
                className,
                // Phone: a sheet from the bottom, never taller than what is
                // visible (dvh follows the browser bars and the keyboard),
                // scrolling inside. Centred, a long dialog put its Save below
                // the screen. Last, so a page's own max-h/width does not undo it.
                "max-sm:inset-x-0 max-sm:bottom-0 max-sm:top-auto max-sm:left-0 max-sm:w-full max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:max-h-[92dvh] max-sm:rounded-t-2xl max-sm:p-5 max-sm:rounded-b-none"
            )}
            {...props}
        >
            {children}
            <DialogPrimitive.Close className="absolute right-3 top-3 grid size-9 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-hidden focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none max-sm:size-11">
                <X className="size-5" />
                <span className="sr-only">{i18n.t("common.close")}</span>
            </DialogPrimitive.Close>
        </Panel>
    </DialogPortal>
))
DialogContent.displayName = DialogPrimitive.Content.displayName

const DialogHeader = ({
    className,
    ...props
}: React.HTMLAttributes<HTMLDivElement>) => (
    <div
        className={cn(
            "flex flex-col space-y-1.5 pr-9 text-left",
            className
        )}
        {...props}
    />
)
DialogHeader.displayName = "DialogHeader"

const DialogFooter = ({
    className,
    ...props
}: React.HTMLAttributes<HTMLDivElement>) => (
    <div
        className={cn(
            // Pinned to the bottom of the dialog while its content scrolls:
            // Save and Cancel are always on screen, however long the form.
            "sticky -bottom-6 z-10 -mx-6 -mb-6 mt-2 flex flex-col-reverse gap-2 border-t bg-card px-6 py-3 sm:flex-row sm:justify-end max-sm:-bottom-5 max-sm:-mx-5 max-sm:-mb-5 max-sm:px-5 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]",
            className
        )}
        {...props}
    />
)
DialogFooter.displayName = "DialogFooter"

const DialogTitle = React.forwardRef<
    React.ElementRef<typeof DialogPrimitive.Title>,
    React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title>
>(({ className, ...props }, ref) => (
    <DialogPrimitive.Title
        ref={ref}
        className={cn(
            "wrap-anywhere text-lg font-semibold leading-tight",
            className
        )}
        {...props}
    />
))
DialogTitle.displayName = DialogPrimitive.Title.displayName

const DialogDescription = React.forwardRef<
    React.ElementRef<typeof DialogPrimitive.Description>,
    React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description>
>(({ className, ...props }, ref) => (
    <DialogPrimitive.Description
        ref={ref}
        className={cn("text-sm text-muted-foreground", className)}
        {...props}
    />
))
DialogDescription.displayName = DialogPrimitive.Description.displayName

export {
    Dialog,
    DialogPortal,
    DialogOverlay,
    DialogClose,
    DialogTrigger,
    DialogContent,
    DialogHeader,
    DialogFooter,
    DialogTitle,
    DialogDescription,
}
