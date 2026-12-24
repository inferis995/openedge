import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { Check, ExternalLink, Minus } from '@/components/icons';
import { customFieldsApi, type CustomEntity, type CustomFieldDef } from '@/api/customFields';
import { formatValue, isEmpty, optionLabel } from '@/lib/customFields';
import { OptionChip } from './CustomFieldInput';

const linkPath: Partial<Record<CustomEntity, (id: number) => string>> = {
    production_order: (id) => `/production-orders/${id}`,
    lot: () => '/traceability',
    article: () => '/articles',
};

/**
 * A value as it reads in a detail or a list: the option as its coloured
 * chip, a yes/no mark, a link to the record linked, a web address and an
 * e-mail address that open, a number with its unit. An empty value is a
 * dash.
 */
export function CustomFieldValue({ def, value, lang, className }: { def: CustomFieldDef; value: unknown; lang: string; className?: string }) {
    if (isEmpty(value)) return <span className="text-muted-foreground">—</span>;
    switch (def.type) {
        case 'choice': {
            const o = def.options?.find((x) => x.value === value);
            return <OptionChip label={o ? optionLabel(o, lang) : String(value)} color={o?.color} className={className} />;
        }
        case 'multi_choice':
            return (
                <span className="inline-flex flex-wrap gap-1">
                    {(Array.isArray(value) ? value : [value]).map((v) => {
                        const o = def.options?.find((x) => x.value === v);
                        return <OptionChip key={String(v)} label={o ? optionLabel(o, lang) : String(v)} color={o?.color} />;
                    })}
                </span>
            );
        case 'boolean':
            return value
                ? <span className="inline-flex items-center gap-1 text-status-good"><Check className="size-4" aria-hidden />{formatValue(def, value, lang)}</span>
                : <span className="inline-flex items-center gap-1 text-muted-foreground"><Minus className="size-4" aria-hidden />{formatValue(def, value, lang)}</span>;
        case 'url':
            return (
                <a href={String(value)} target="_blank" rel="noopener noreferrer" className="inline-flex max-w-full items-center gap-1 truncate text-primary underline-offset-2 hover:underline">
                    <span className="truncate">{String(value).replace(/^https?:\/\//, '')}</span><ExternalLink className="size-3 shrink-0" aria-hidden />
                </a>
            );
        case 'email':
            return <a href={`mailto:${String(value)}`} className="text-primary underline-offset-2 hover:underline">{String(value)}</a>;
        case 'link':
            return <LinkValue def={def} id={Number(value)} />;
        case 'long_text':
            return <span className={className ?? 'whitespace-pre-line'}>{String(value)}</span>;
        case 'number':
        case 'integer':
            return <span className="tabular-nums">{formatValue(def, value, lang)}</span>;
    }
    return <span className={className}>{formatValue(def, value, lang)}</span>;
}

function LinkValue({ def, id }: { def: CustomFieldDef; id: number }) {
    const entity = (def.link_entity || 'lot') as CustomEntity;
    const { data } = useQuery({
        queryKey: ['cf-link-label', entity, id],
        queryFn: () => customFieldsApi.lookup(entity, '', [id]),
        staleTime: 60_000,
    });
    const label = data?.find((x) => x.id === id)?.label ?? `#${id}`;
    const to = linkPath[entity]?.(id);
    return to ? <Link to={to} className="font-medium text-primary underline-offset-2 hover:underline">{label}</Link> : <span className="font-medium">{label}</span>;
}
