// The routes of the interlocks and the sequences (docs/modules/SEQUENCES.md), mounted by App.tsx.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const InterlocksPage = lazyPage(() => import('@/pages/InterlocksPage'));
const SequencesPage = lazyPage(() => import('@/pages/SequencesPage'));
const SequenceRunPage = lazyPage(() => import('@/pages/SequenceRunPage'));

export const sequencesRoutes = (
    <>
        <Route path="/interlocks" element={<InterlocksPage />} />
        <Route path="/sequences" element={<SequencesPage />} />
        <Route path="/sequences/runs/:id" element={<SequenceRunPage />} />
    </>
);
