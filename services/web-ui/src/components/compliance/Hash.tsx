/** A fingerprint in a table: its start, the whole of it on hover; whole where there is room or on paper. */
export default function Hash({ value, full }: { value: string; full?: boolean }) {
    return <code className={full ? 'break-all font-mono text-xs font-normal' : 'font-mono text-xs text-muted-foreground'} title={full ? undefined : value}>{full ? value : value.slice(0, 10)}</code>;
}
