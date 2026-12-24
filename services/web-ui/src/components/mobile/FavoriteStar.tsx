import { Star, StarFilled } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { useFavorites } from '@/hooks/useFavorites';
import { cn } from '@/lib/utils';

/** Adds a tag or a machine to the user's favorites, or takes it away. */
export function FavoriteStar({ tagId, machinePath, className }: { tagId?: number; machinePath?: string; className?: string }) {
    const { t } = useTranslation();
    const fav = useFavorites();
    const current = tagId ? fav.tagFavorite(tagId) : machinePath ? fav.machineFavorite(machinePath) : undefined;
    const busy = fav.addTag.isPending || fav.addMachine.isPending || fav.remove.isPending;
    const toggle = async () => {
        try {
            if (current) await fav.remove.mutateAsync(current.id);
            else if (tagId) await fav.addTag.mutateAsync(tagId);
            else if (machinePath) await fav.addMachine.mutateAsync(machinePath);
        } catch {
            toast.error(t('mobile.favorites.save_failed'));
        }
    };
    const label = current ? t('mobile.favorites.remove') : t('mobile.favorites.add');
    return (
        <Button type="button" variant="ghost" size="icon" onClick={toggle} disabled={busy}
            aria-pressed={!!current} aria-label={label} title={label}
            className={cn('size-11 md:size-8 shrink-0', className)}>
            {current ? <StarFilled className="size-5 text-primary" /> : <Star className="size-5 text-muted-foreground" />}
        </Button>
    );
}
