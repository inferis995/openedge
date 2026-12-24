import { Fragment } from 'react';
import type { IconType } from '@/components/icons';
import { MoreHorizontal } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { cn } from '@/lib/utils';

export interface RowAction {
    id: string;
    label: string;
    icon?: IconType;
    onSelect: () => void;
    destructive?: boolean;
    disabled?: boolean;
    /** Drawn as a labelled button in the row, not only in the menu. */
    primary?: boolean;
    /** A line before it in the menu (before the destructive ones, typically). */
    separatorBefore?: boolean;
}

/**
 * The actions of a table row: the one or two used most as labelled buttons,
 * all of them — those included — in a "…" menu with their names. A row of
 * five bare icons asked the user to guess which pencil wrote to the PLC and
 * which one opened the settings.
 */
export function RowActions({ actions, label, className }: { actions: RowAction[]; label: string; className?: string }) {
    const { t } = useTranslation();
    const visible = actions.filter((a) => a.primary);
    return (
        <div className={cn('flex items-center justify-end gap-1', className)} onClick={(e) => e.stopPropagation()}>
            {visible.map((a) => (
                <Button key={a.id} variant="outline" size="sm" className="h-8 gap-1.5 px-2.5 text-xs" onClick={a.onSelect} disabled={a.disabled}>
                    {a.icon && <a.icon className="size-4" aria-hidden />}
                    {a.label}
                </Button>
            ))}
            <DropdownMenu>
                <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon" className="size-8" aria-label={t('coreTables.more_actions', { name: label })}
                        title={t('coreTables.more_actions', { name: label })} data-testid="row-actions">
                        <MoreHorizontal className="size-4" aria-hidden />
                    </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="min-w-48">
                    <DropdownMenuLabel className="max-w-64 truncate text-xs font-normal text-muted-foreground">{label}</DropdownMenuLabel>
                    {actions.map((a) => (
                        <Fragment key={a.id}>
                            {a.separatorBefore && <DropdownMenuSeparator />}
                            <DropdownMenuItem onSelect={a.onSelect} disabled={a.disabled}
                                className={cn('gap-2', a.destructive && 'text-destructive focus:text-destructive')}>
                                {a.icon && <a.icon className="size-4" aria-hidden />}
                                {a.label}
                            </DropdownMenuItem>
                        </Fragment>
                    ))}
                </DropdownMenuContent>
            </DropdownMenu>
        </div>
    );
}
