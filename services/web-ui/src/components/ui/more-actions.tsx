import { Fragment } from 'react';
import { useTranslation } from 'react-i18next';
import { MoreHorizontal, type IconType } from '@/components/icons';
import { Button } from '@/components/ui/button';
import {
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';

export interface MoreAction {
    id: string;
    label: string;
    icon?: IconType;
    onSelect: () => void;
    destructive?: boolean;
    disabled?: boolean;
    separatorBefore?: boolean;
}

/**
 * The less used actions of a page or of a panel (import, export, print…), in
 * a menu next to the two that stay in sight. A header with six buttons hides
 * the one that matters, and on a phone fills the first screen.
 */
export function MoreActions({ actions, label, size = 'md' }: {
    actions: (MoreAction | false | null | undefined)[];
    label?: string;
    /** 'sm' beside small buttons. */
    size?: 'md' | 'sm';
}) {
    const { t } = useTranslation();
    const list = actions.filter((a): a is MoreAction => !!a);
    if (list.length === 0) return null;
    const name = label ?? t('common.more_actions');
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button variant="outline" size="icon" aria-label={name} title={name} data-slot="more-actions" className={size === 'sm' ? 'size-8' : undefined}>
                    <MoreHorizontal className="size-4" aria-hidden />
                </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-52">
                {list.map((a) => (
                    <Fragment key={a.id}>
                        {a.separatorBefore && <DropdownMenuSeparator />}
                        <DropdownMenuItem onSelect={a.onSelect} disabled={a.disabled}
                            className={a.destructive ? 'text-destructive focus:text-destructive' : undefined}>
                            {a.icon && <a.icon className="size-4" aria-hidden />}
                            {a.label}
                        </DropdownMenuItem>
                    </Fragment>
                ))}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}
