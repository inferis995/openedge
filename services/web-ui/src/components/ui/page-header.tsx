import type { IconType } from '@/components/icons';
import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ChevronRight } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';

export interface PageCrumb {
    label: ReactNode;
    to?: string;
}

interface PageHeaderProps {
    title: ReactNode;
    /** One line: what the page is for. */
    description?: ReactNode;
    /** Accepted and not drawn: the menu already shows it, and half the pages had none. */
    icon?: IconType;
    /**
     * Where the page sits, for detail pages and settings (the header's trail
     * already names the page; this is for a trail inside the page).
     */
    breadcrumbs?: PageCrumb[];
    /** The page's main action, a primary button: drawn rightmost. */
    actions?: ReactNode;
    /** Secondary actions (outline / ghost buttons, links), drawn before the main one. */
    secondaryActions?: ReactNode;
    /** Anything under the title that belongs to the header: version, status pills. */
    children?: ReactNode;
    className?: string;
}

/**
 * The top of every page: title, a one-line description, the actions.
 *
 * Pages were written in parallel and each drew its own — h1 or h2, bold or
 * semibold, icon or not, buttons wrapping under the title on a phone. This is
 * the one header: the title is the page's only h1, actions sit on the right
 * when there is room for both, and under the title otherwise.
 */
export function PageHeader({ title, description, breadcrumbs, actions, secondaryActions, children, className }: PageHeaderProps) {
    const { t } = useTranslation();
    return (
        // A lone icon (a refresh, the menu of the rarer actions) stays beside
        // the title on a phone too, instead of taking a line for itself.
        <div className={cn('flex flex-wrap items-start justify-between gap-x-6 gap-y-3 has-[[data-slot=page-actions]>:is([data-slot=more-actions],[data-slot=icon-button]):only-child]:flex-nowrap', className)} data-slot="page-header">
            <div className="min-w-0 grow basis-full space-y-1 sm:basis-96">
                {breadcrumbs && breadcrumbs.length > 0 && (
                    <nav aria-label={t('shell.breadcrumb')} className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
                        {breadcrumbs.map((c, i) => (
                            <span key={i} className="inline-flex items-center gap-1">
                                {i > 0 && <ChevronRight className="size-3" aria-hidden />}
                                {c.to ? <Link to={c.to} className="hover:text-foreground hover:underline">{c.label}</Link> : <span>{c.label}</span>}
                            </span>
                        ))}
                    </nav>
                )}
                <h1 className="min-w-0 text-2xl font-semibold">{title}</h1>
                {description && <p className="max-w-[72ch] text-sm text-muted-foreground">{description}</p>}
                {children}
            </div>
            {(actions || secondaryActions) && (
                <div className="flex max-w-full shrink-0 flex-wrap items-center gap-2" data-slot="page-actions">
                    {secondaryActions}
                    {actions}
                </div>
            )}
        </div>
    );
}
