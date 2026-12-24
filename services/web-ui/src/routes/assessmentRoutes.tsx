// The pages of the Assessment module (Sicurezza OT pack,
// docs/modules/ASSESSMENT.md), mounted by App.tsx with one line each. Called as
// functions, not rendered as components: the router reads <Route> elements
// (fragments included) among its children.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const AssessmentsPage = lazyPage(() => import('@/pages/assessment/AssessmentsPage'));
const AssessmentDetailPage = lazyPage(() => import('@/pages/assessment/AssessmentDetailPage'));
const InterviewPage = lazyPage(() => import('@/pages/assessment/InterviewPage'));
const RemediationActionsPage = lazyPage(() => import('@/pages/assessment/RemediationActionsPage'));
const AssessmentSettingsPage = lazyPage(() => import('@/pages/assessment/AssessmentSettingsPage'));

/** The operational pages, inside the main layout. */
export function assessmentRoutes() {
    return (
        <>
            <Route path="/assessments" element={<AssessmentsPage />} />
            <Route path="/assessments/actions" element={<RemediationActionsPage />} />
            <Route path="/assessments/:id" element={<AssessmentDetailPage />} />
            <Route path="/assessments/:id/interview" element={<InterviewPage />} />
        </>
    );
}

/** The settings page, a child of /settings. */
export function assessmentSettingsRoutes() {
    return <Route path="modules/assessment" element={<AssessmentSettingsPage />} />;
}
