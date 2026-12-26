import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { tagsApi } from '@/api/tags';
import { CircleCheck } from '@/components/icons';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { linkOf, nameOf, usesByKind } from './tagUse';

/** Everything that reads or writes the tag, before it is changed or deleted. */
export function TagUsage({ tagId }: { tagId: number }) {
    const { t } = useTranslation();
    const { data, isPending, error, refetch } = useQuery({ queryKey: ['tags', 'usage', tagId], queryFn: () => tagsApi.usage(tagId) });
    if (error) return <ErrorState title={t('tagUse.failed')} error={error} onRetry={() => void refetch()} />;
    if (isPending) return <p className="py-6 text-sm text-muted-foreground" role="status">{t('tagUse.loading')}</p>;
    if (data.length === 0) return <EmptyState icon={CircleCheck} title={t('tagUse.none_title')} description={t('tagUse.none_text')} />;
    return (
        <dl className="divide-y">
            {usesByKind(data).map(([kind, uses]) => (
                <div key={kind} className="grid gap-x-6 gap-y-1 py-3 first:pt-0 sm:grid-cols-[11rem_minmax(0,1fr)]">
                    <dt className="text-sm text-muted-foreground">{t(`tagUse.kind.${kind}`)}</dt>
                    <dd>
                        <ul className="space-y-1 text-sm">
                            {uses.map((u, i) => {
                                const to = linkOf(u);
                                return (
                                    <li key={i} className="font-medium wrap-anywhere">
                                        {to ? <Link to={to} className="text-primary hover:underline">{nameOf(u)}</Link> : nameOf(u)}
                                    </li>
                                );
                            })}
                        </ul>
                    </dd>
                </div>
            ))}
        </dl>
    );
}
