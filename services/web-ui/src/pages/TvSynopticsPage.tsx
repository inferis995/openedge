import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight, Tv } from '@/components/icons';

import PinnedSynopticCard from '@/components/synoptics/PinnedSynopticCard';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { WallScreen } from '@/components/WallScreen';
import { usePinnedSynoptics } from '@/hooks/usePinnedSynoptics';

// The pinned synoptics on a wall screen, one after the other every 15 s. Same
// pattern as the OEE screen (/tv/oee).
const ROTATE_MS = 15_000;

export default function TvSynopticsPage() {
    const { t } = useTranslation();
    const { pins } = usePinnedSynoptics();
    const [idx, setIdx] = useState(0);
    const [room, setRoom] = useState<{ w: number; h: number } | null>(null);
    const [box, setBox] = useState<HTMLDivElement | null>(null);

    useEffect(() => {
        if (pins.length <= 1) return;
        const id = setInterval(() => setIdx(i => (i + 1) % pins.length), ROTATE_MS);
        return () => clearInterval(id);
    }, [pins.length]);

    // The drawing takes all the room there is, also after the window changes.
    useEffect(() => {
        if (!box) return;
        const measure = () => setRoom({ w: box.clientWidth, h: box.clientHeight });
        measure();
        window.addEventListener('resize', measure);
        return () => window.removeEventListener('resize', measure);
    }, [box]);

    const safeIdx = pins.length === 0 ? 0 : idx % pins.length;
    const step = (d: number) => setIdx((safeIdx + d + pins.length) % pins.length);

    return (
        <WallScreen title={t('nav.synoptics')} night exitTo="/"
            aside={pins.length > 1 && (
                <div className="flex items-center gap-1">
                    <Button variant="ghost" size="icon" onClick={() => step(-1)} aria-label={t('common.previous')}><ChevronLeft size={20} /></Button>
                    {pins.length <= 8 ? pins.map((id, i) => (
                        <Button key={id} variant={i === safeIdx ? 'secondary' : 'ghost'} size="icon" onClick={() => setIdx(i)}
                            aria-label={t('tvSynoptics.page', { n: i + 1 })} aria-current={i === safeIdx || undefined}>{i + 1}</Button>
                    )) : <span className="min-w-12 text-center text-muted-foreground">{safeIdx + 1} / {pins.length}</span>}
                    <Button variant="ghost" size="icon" onClick={() => step(1)} aria-label={t('common.next')}><ChevronRight size={20} /></Button>
                </div>
            )}>
            {pins.length === 0 ? (
                <div className="m-auto">
                    <EmptyState icon={Tv} title={t('tvSynoptics.empty')} description={t('tvSynoptics.empty_desc')}
                        action={<Button asChild><Link to="/synoptics">{t('tvSynoptics.go_pin')}</Link></Button>} />
                </div>
            ) : (
                <div ref={setBox} className="flex min-h-[60vh] flex-1 items-center justify-center overflow-hidden">
                    {room && (
                        <PinnedSynopticCard
                            key={pins[safeIdx]}
                            synopticId={pins[safeIdx]}
                            height={Math.max(300, room.h)}
                            maxWidth={Math.max(280, room.w)}
                            showTitle={false}
                            fitContent
                        />
                    )}
                </div>
            )}
        </WallScreen>
    );
}
