import { useDeferredValue, useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Cog, Cpu, Tag as TagIcon } from '@/components/icons';
import {
    CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList,
} from '@/components/ui/command';
import { matchesQuery, scorePage, QUICK_SEARCH_EVENT as OPEN_EVENT } from '@/components/layout/navigation';
import { useNavigation } from '@/hooks/useNavigation';
import { tagsApi } from '@/api/tags';
import { gatewaysApi } from '@/api/gateways';
import { alarmsApi } from '@/api/alarms';
import { unsApi } from '@/api/uns';
import { PriorityMark } from '@/components/ui/priority-mark';
import { severityPriority } from '@/lib/status';
import { driverLabel, gatewayName } from '@/lib/gatewayDrivers';

// cmdk identifies an entry by its value; two pages can share a label, so the
// value is "label␟id" and the filter scores the label only.
const SEP = '␟';
// cmdk writes data-disabled="false" on every result, which the item's own
// data-disabled: rules take for disabled: faded and deaf to the pointer.
const ITEM = 'gap-3 data-disabled:pointer-events-auto data-disabled:opacity-100';
const filter = (value: string, search: string, keywords?: string[]) =>
    scorePage(value.split(SEP)[0], search, keywords);

const MAX = 6;

/**
 * The command palette, Ctrl+K (Cmd+K on a Mac): pages and settings by name or
 * by what they are for, and — from two letters on — the organization's tags,
 * machines, gateways and active alarms. Arrows move, Enter opens, Esc closes.
 */
export default function QuickSearch() {
    const [open, setOpen] = useState(false);
    const [search, setSearch] = useState('');
    const q = useDeferredValue(search.trim());
    const navigate = useNavigate();
    const { t } = useTranslation();
    const { nav, settings } = useNavigation();

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
                e.preventDefault();
                setOpen((o) => !o);
            }
        };
        const onOpen = () => setOpen(true);
        window.addEventListener('keydown', onKey);
        window.addEventListener(OPEN_EVENT, onOpen);
        return () => {
            window.removeEventListener('keydown', onKey);
            window.removeEventListener(OPEN_EVENT, onOpen);
        };
    }, []);

    const records = open && q.length >= 2;
    // The same query keys as the pages: what a page loaded is reused here.
    const { data: tags = [] } = useQuery({ queryKey: ['tags', 'all'], queryFn: tagsApi.getAllTags, enabled: open, staleTime: 60_000 });
    const { data: gateways = [] } = useQuery({ queryKey: ['gateways', 'all'], queryFn: () => gatewaysApi.getAll(), enabled: open, staleTime: 60_000 });
    const { data: alarms = [] } = useQuery({ queryKey: ['alarms-active-count'], queryFn: alarmsApi.getActiveAlarms, enabled: open });
    const { data: uns } = useQuery({
        queryKey: ['palette-uns', q],
        queryFn: () => unsApi.search(q),
        enabled: records,
        staleTime: 30_000,
        retry: false,
    });

    const found = useMemo(() => {
        if (!records) return null;
        const gwName = new Map(gateways.map((g) => [g.id, gatewayName(g)]));
        // The active-alarm list carries the tag's name (alias, else address).
        const alarmName = (a: (typeof alarms)[number]) => a.tag_name || `#${a.tag_id}`;
        const tagHits = tags
            .filter((tg) => matchesQuery(`${tg.alias ?? ''} ${tg.code}`, q))
            .slice(0, MAX)
            .map((tg) => ({ id: tg.id, label: tg.alias || tg.code, detail: [tg.code, gwName.get(tg.gateway_id)].filter(Boolean).join(', ') }));
        const gwHits = gateways.filter((g) => matchesQuery(`${gatewayName(g)} ${g.driver_type}`, q)).slice(0, MAX);
        const alarmHits = alarms
            .filter((a) => matchesQuery(`${alarmName(a)} ${a.message ?? ''}`, q))
            .slice(0, MAX)
            .map((a) => ({ ...a, name: alarmName(a) }));
        // Machines: the namespace's search answers measures; their parent
        // (site/area/line/machine) is the machine.
        const machines = new Map<string, string>();
        for (const n of uns?.children ?? []) {
            const parts = n.path.split('/');
            const machinePath = n.kind === 'machine' ? n.path : n.kind === 'measure' && parts.length >= 5 ? parts.slice(0, -1).join('/') : '';
            if (machinePath && !machines.has(machinePath)) {
                machines.set(machinePath, n.kind === 'machine' ? (n.label || n.name) : machinePath.split('/').pop() ?? machinePath);
            }
        }
        return { tagHits, gwHits, alarmHits, machines: [...machines.entries()].slice(0, MAX) };
    }, [records, tags, gateways, alarms, uns, q]);

    const go = (path: string) => {
        setOpen(false);
        setSearch('');
        navigate(path);
    };

    return (
        <CommandDialog open={open} onOpenChange={(o) => { setOpen(o); if (!o) setSearch(''); }} filter={filter}
            title={t('shell.search.title')} description={t('shell.search.description')}>
            <CommandInput placeholder={t('shell.search.placeholder')} value={search} onValueChange={setSearch} />
            <CommandList>
                <CommandEmpty>{t('shell.search.empty')}</CommandEmpty>
                {found && found.alarmHits.length > 0 && (
                    <CommandGroup heading={t('shell.search.alarms')}>
                        {found.alarmHits.map((a) => (
                            <CommandItem key={`a${a.id}`} value={`${a.name} ${a.message ?? ''}${SEP}a${a.id}`} onSelect={() => go(`/alarms/${a.id}`)} className={ITEM}>
                                <PriorityMark level={severityPriority(a.severity)} label={t(`alarmsPage.severity_${a.severity}`, { defaultValue: a.severity })} />
                                <div className="min-w-0 flex-1">
                                    <div className="truncate font-medium">{a.name}</div>
                                    <div className="truncate text-xs text-muted-foreground">{a.message}</div>
                                </div>
                            </CommandItem>
                        ))}
                    </CommandGroup>
                )}
                {found && found.tagHits.length > 0 && (
                    <CommandGroup heading={t('shell.search.tags')}>
                        {found.tagHits.map((tg) => (
                            <CommandItem key={`t${tg.id}`} value={`${tg.label} ${tg.detail}${SEP}t${tg.id}`} onSelect={() => go(`/tags?q=${encodeURIComponent(tg.label)}`)} className={ITEM}>
                                <TagIcon size={16} className="shrink-0 text-muted-foreground" aria-hidden />
                                <div className="min-w-0">
                                    <div className="truncate font-medium">{tg.label}</div>
                                    <div className="truncate text-xs text-muted-foreground">{tg.detail}</div>
                                </div>
                            </CommandItem>
                        ))}
                    </CommandGroup>
                )}
                {found && found.machines.length > 0 && (
                    <CommandGroup heading={t('shell.search.machines')}>
                        {found.machines.map(([path, label]) => (
                            <CommandItem key={`m${path}`} value={`${label} ${path}${SEP}m${path}`} onSelect={() => go(`/uns?path=${encodeURIComponent(path)}`)} className={ITEM}>
                                <Cog size={16} className="shrink-0 text-muted-foreground" aria-hidden />
                                <div className="min-w-0">
                                    <div className="truncate font-medium">{label}</div>
                                    <div className="truncate text-xs text-muted-foreground">{path}</div>
                                </div>
                            </CommandItem>
                        ))}
                    </CommandGroup>
                )}
                {found && found.gwHits.length > 0 && (
                    <CommandGroup heading={t('shell.search.gateways')}>
                        {found.gwHits.map((g) => (
                            <CommandItem key={`g${g.id}`} value={`${gatewayName(g)} ${g.driver_type}${SEP}g${g.id}`} onSelect={() => go(`/gateways?q=${encodeURIComponent(gatewayName(g))}`)} className={ITEM}>
                                <Cpu size={16} className="shrink-0 text-muted-foreground" aria-hidden />
                                <div className="min-w-0">
                                    <div className="truncate font-medium">{gatewayName(g)}</div>
                                    <div className="truncate text-xs text-muted-foreground">{driverLabel(g.driver_type)}</div>
                                </div>
                            </CommandItem>
                        ))}
                    </CommandGroup>
                )}
                {[...nav, ...settings.map((s) => ({ ...s, key: s.key, settings: true }))].map((section) => (
                    <CommandGroup key={section.key} heading={'settings' in section ? `${t('nav.settings')}: ${t(section.key)}` : t(section.key)}>
                        {section.items.map((item) => {
                            const label = t(item.key);
                            const hint = item.hint ? t(item.hint) : '';
                            return (
                                <CommandItem
                                    key={item.path}
                                    value={`${label}${SEP}${item.path}`}
                                    keywords={[hint, t(section.key), item.path]}
                                    onSelect={() => go(item.path)}
                                    className={`${ITEM} items-start py-2`}
                                >
                                    <item.icon size={16} className="mt-0.5 shrink-0 text-muted-foreground" aria-hidden />
                                    <div className="min-w-0">
                                        <div className="font-medium">{label}</div>
                                        {hint && <div className="text-xs text-muted-foreground truncate">{hint}</div>}
                                    </div>
                                </CommandItem>
                            );
                        })}
                    </CommandGroup>
                ))}
            </CommandList>
            <div className="hidden items-center gap-3 border-t px-3 py-2 text-xs text-muted-foreground sm:flex" aria-hidden>
                <span><kbd className="rounded border px-1">↑</kbd> <kbd className="rounded border px-1">↓</kbd> {t('shell.search.kbd_move')}</span>
                <span><kbd className="rounded border px-1">↵</kbd> {t('shell.search.kbd_open')}</span>
                <span><kbd className="rounded border px-1">Esc</kbd> {t('shell.search.kbd_close')}</span>
            </div>
        </CommandDialog>
    );
}
