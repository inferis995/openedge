import * as React from "react"
import * as TabsPrimitive from "@radix-ui/react-tabs"

import { cn } from "@/lib/utils"

const Tabs = TabsPrimitive.Root

const TabsList = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.List>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.List>
>(({ className, ...props }, ref) => {
  const strip = React.useRef<HTMLDivElement>(null)
  React.useImperativeHandle(ref, () => strip.current as HTMLDivElement)

  // On a phone the open tab can be one that the strip does not show, after a
  // link such as ?tab=…: bring it in. Only the strip moves, never the page.
  React.useEffect(() => {
    const el = strip.current
    if (!el) return
    const show = () => {
      const tab = el.querySelector<HTMLElement>("[role=tab][data-state=active]")
      if (!tab) return
      const a = tab.getBoundingClientRect(), b = el.getBoundingClientRect()
      if (a.left < b.left || a.right > b.right) el.scrollLeft += (a.left + a.right - b.left - b.right) / 2
    }
    show()
    const watch = new MutationObserver(show)
    watch.observe(el, { attributes: true, attributeFilter: ["data-state"], subtree: true })
    return () => watch.disconnect()
  }, [])

  return (
  <TabsPrimitive.List
    ref={strip}
    className={cn(
      // Tab strips are wider than a phone: scroll the strip rather than the
      // page, fade the side where more tabs are, and keep the triggers from
      // being squeezed to nothing.
      "flex h-auto w-full max-w-full items-stretch justify-start gap-1",
      "scroll-hint-x overflow-x-auto border-b border-border text-muted-foreground [scrollbar-width:none]",
      "*:shrink-0",
      className
    )}
    {...props}
  />
  )
})
TabsList.displayName = TabsPrimitive.List.displayName

const TabsTrigger = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Trigger>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Trigger
    ref={ref}
    className={cn(
      "-mb-px inline-flex items-center justify-center gap-1.5 whitespace-nowrap border-b-2 border-transparent px-3 py-2 text-sm font-medium transition-colors hover:text-foreground focus-visible:-outline-offset-2 disabled:pointer-events-none disabled:opacity-50 max-sm:min-h-11 data-[state=active]:border-primary data-[state=active]:text-foreground",
      className
    )}
    {...props}
  />
))
TabsTrigger.displayName = TabsPrimitive.Trigger.displayName

const TabsContent = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Content>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Content
    ref={ref}
    className={cn(
      "mt-4 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background",
      className
    )}
    {...props}
  />
))
TabsContent.displayName = TabsPrimitive.Content.displayName

export { Tabs, TabsList, TabsTrigger, TabsContent }
