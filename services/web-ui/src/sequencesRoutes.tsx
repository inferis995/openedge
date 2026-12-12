// The routes of the interlocks and the sequences (docs/modules/SEQUENCES.md), mounted by App.tsx.
import { Route } from 'react-router-dom';

import InterlocksPage from '@/pages/InterlocksPage';
import SequencesPage from '@/pages/SequencesPage';
import SequenceRunPage from '@/pages/SequenceRunPage';

export const sequencesRoutes = (
    <>
        <Route path="/interlocks" element={<InterlocksPage />} />
        <Route path="/sequences" element={<SequencesPage />} />
        <Route path="/sequences/runs/:id" element={<SequenceRunPage />} />
    </>
);
