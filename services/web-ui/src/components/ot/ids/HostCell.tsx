/** A device in a row: its name with the address under it, or the address alone. */
export function HostCell({ ip, name }: { ip: string; name: string }) {
    if (!ip && !name) return <span className="text-muted-foreground">–</span>;
    if (!name || name === ip) return <span className="font-mono text-xs">{ip}</span>;
    return (
        <div>{name}{ip && <span className="block font-mono text-xs text-muted-foreground">{ip}</span>}</div>
    );
}
