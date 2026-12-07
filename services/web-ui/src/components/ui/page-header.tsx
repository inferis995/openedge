import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ChevronRight } from 'lucide-react';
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
    icon?: LucideIcon;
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
 * from sm upwards and under the title on a phone.
 */
export function PageHeader({ title, description, icon: Icon, breadcrumbs, actions, secondaryActions, children, className }: PageHeaderProps) {
    const { t } = useTranslation();
    return (
        <div className={cn('flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between', className)} data-slot="page-header">
            <div className="min-w-0 space-y-1">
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
                <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight">
                    {Icon && <Icon className="size-6 shrink-0" aria-hidden />}
                    <span className="min-w-0">{title}</span>
                </h1>
                {description && <p className="text-sm text-muted-foreground">{description}</p>}
                {children}
            </div>
            {(actions || secondaryActions) && (
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                    {secondaryActions}
                    {actions}
                </div>
            )}
        </div>
    );
}
