import * as React from "react"
import { cn } from "@/lib/utils"

const STATUS_HEAD = /^(stato|status|state)$/i
const NOTHING = /^[\s–—-]*$/

/** The text of a column header that is there to be seen: "Actions" kept for a screen reader alone is no label. */
function headLabel(th: Element): string {
    const text = (th.textContent || "").trim()
    return th.querySelector(".sr-only")?.textContent?.trim() === text ? "" : text
}

/** A single small button, a row's menu or its bin, that fits beside the title. */
function oneIcon(cell: Element): boolean {
    const buttons = cell.querySelectorAll("button,a[href],input,select")
    return buttons.length === 1 && !(cell.textContent || "").trim() && buttons[0].querySelector("svg") !== null
}

/**
 * What a cell is in the card its row becomes on a phone: the title of the card
 * (the first column), its state (beside the title), the checkbox or arrow in
 * front of it, the menu after it, or a value that is missing and need not take
 * a line.
 */
function stampRow(row: Element, heads: string[]) {
    const cells = Array.from(row.children) as HTMLElement[]
    // One sentence across the table, or a heading between groups of rows.
    const spans = cells.some(cell => cell.hasAttribute("colspan"))
    let title: HTMLElement | undefined
    let state: HTMLElement | undefined
    cells.forEach((cell, i) => {
        // An empty label is the signal for "no prefix": checkbox and
        // action columns have no header text and want none shown.
        const label = heads[i] ?? ""
        cell.setAttribute("data-label", label)
        if (cell.className.includes("max-sm:hidden")) return
        const text = cell.textContent || ""
        let part = ""
        if (spans) part = ""
        else if (!label) {
            if (!text.trim() && !cell.querySelector("button,a,input,select,svg,img,canvas,[style]")) part = "empty"
            else part = !title && cell.querySelector("button,input") ? "select" : oneIcon(cell) ? "menu" : ""
        }
        else if (NOTHING.test(text) && (text.trim() !== "" || cell.childElementCount === 0)) part = "empty"
        else if (!state && STATUS_HEAD.test(label)) { part = "state"; state = cell }
        else if (!title) { part = "title"; title = cell }
        if (part) cell.setAttribute("data-card", part)
        else cell.removeAttribute("data-card")
    })
    // A state with no title beside it is a value like the others.
    if (!title) state?.removeAttribute("data-card")
}

/**
 * A table that becomes a list of cards on a phone.
 *
 * With real data these tables are 750–1100px wide inside a 390px screen. They
 * scrolled sideways, which is technically fine and unusable in practice: you
 * see the first two columns of each row and have to drag to read the rest.
 *
 * Each cell is stamped with the text of its column header and with its part in
 * the card, and CSS below sm turns every row into a card: a title, its state,
 * and label/value pairs. The stamping is done from the DOM rather than through
 * a column-definition API because that way every table gets it without being
 * rewritten, and a table whose header changes stays correct without anyone
 * remembering to update a parallel list.
 */
const Table = React.forwardRef<
    HTMLTableElement,
    React.HTMLAttributes<HTMLTableElement>
>(({ className, ...props }, ref) => {
    const inner = React.useRef<HTMLTableElement | null>(null)

    React.useEffect(() => {
        const table = inner.current
        if (!table) return

        const stamp = (rows?: Set<Element>) => {
            const heads = Array.from(table.querySelectorAll("thead th"))
                .map(headLabel)
            ;(rows ?? table.querySelectorAll("tbody tr")).forEach(row => stampRow(row, heads))
        }
        stamp()

        // Rows arrive after the first render, and change on every filter,
        // sort and page; a value may arrive where there was none. Restamping
        // on mutation keeps the cards honest, and only the rows that changed.
        const observer = new MutationObserver(records => {
            const rows = new Set<Element>()
            for (const { target } of records) {
                const row = (target instanceof Element ? target : target.parentElement)?.closest("tbody tr")
                if (!row) return stamp()
                rows.add(row)
            }
            stamp(rows)
        })
        observer.observe(table, { childList: true, characterData: true, subtree: true })
        return () => observer.disconnect()
    })

    return (
        <div className="relative w-full overflow-auto">
            <table
                ref={node => {
                    inner.current = node
                    if (typeof ref === "function") ref(node)
                    else if (ref) ref.current = node
                }}
                className={cn("responsive-table w-full caption-bottom text-sm", className)}
                {...props}
            />
        </div>
    )
})
Table.displayName = "Table"

const TableHeader = React.forwardRef<
    HTMLTableSectionElement,
    React.HTMLAttributes<HTMLTableSectionElement>
>(({ className, ...props }, ref) => (
    <thead ref={ref} className={cn("[&_tr]:border-b [&_tr]:bg-muted/70 [&_tr]:hover:bg-muted/70", className)} {...props} />
))
TableHeader.displayName = "TableHeader"

const TableBody = React.forwardRef<
    HTMLTableSectionElement,
    React.HTMLAttributes<HTMLTableSectionElement>
>(({ className, ...props }, ref) => (
    <tbody
        ref={ref}
        className={cn("[&_tr:last-child]:border-0", className)}
        {...props}
    />
))
TableBody.displayName = "TableBody"

const TableFooter = React.forwardRef<
    HTMLTableSectionElement,
    React.HTMLAttributes<HTMLTableSectionElement>
>(({ className, ...props }, ref) => (
    <tfoot
        ref={ref}
        className={cn(
            "border-t bg-muted/50 font-medium last:[&>tr]:border-b-0",
            className
        )}
        {...props}
    />
))
TableFooter.displayName = "TableFooter"

const TableRow = React.forwardRef<
    HTMLTableRowElement,
    React.HTMLAttributes<HTMLTableRowElement>
>(({ className, ...props }, ref) => (
    <tr
        ref={ref}
        className={cn(
            "border-b hover:bg-muted/60 data-[state=selected]:bg-primary/8",
            className
        )}
        {...props}
    />
))
TableRow.displayName = "TableRow"

const TableHead = React.forwardRef<
    HTMLTableCellElement,
    React.ThHTMLAttributes<HTMLTableCellElement>
>(({ className, ...props }, ref) => (
    <th
        ref={ref}
        className={cn(
            "h-9 px-3 text-left align-middle text-xs font-semibold text-muted-foreground first:pl-4 last:pr-4 has-[[role=checkbox]]:pr-0",
            className
        )}
        {...props}
    />
))
TableHead.displayName = "TableHead"

const TableCell = React.forwardRef<
    HTMLTableCellElement,
    React.TdHTMLAttributes<HTMLTableCellElement>
>(({ className, ...props }, ref) => (
    <td
        ref={ref}
        className={cn("px-3 py-2.5 align-middle first:pl-4 last:pr-4 has-[[role=checkbox]]:pr-0", className)}
        {...props}
    />
))
TableCell.displayName = "TableCell"

const TableCaption = React.forwardRef<
    HTMLTableCaptionElement,
    React.HTMLAttributes<HTMLTableCaptionElement>
>(({ className, ...props }, ref) => (
    <caption
        ref={ref}
        className={cn("mt-4 text-sm text-muted-foreground", className)}
        {...props}
    />
))
TableCaption.displayName = "TableCaption"

export {
    Table,
    TableHeader,
    TableBody,
    TableFooter,
    TableHead,
    TableRow,
    TableCell,
    TableCaption,
}
