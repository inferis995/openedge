// The pages of the Assessment module (Sicurezza OT pack,
// docs/modules/ASSESSMENT.md), mounted by App.tsx with one line each. Called as
// functions, not rendered as components: the router reads <Route> elements
// (fragments included) among its children.
import { Route } from 'react-router-dom';
import AssessmentsPage from '@/pages/assessment/AssessmentsPage';
import AssessmentDetailPage from '@/pages/assessment/AssessmentDetailPage';
import InterviewPage from '@/pages/assessment/InterviewPage';
import RemediationActionsPage from '@/pages/assessment/RemediationActionsPage';
import AssessmentSettingsPage from '@/pages/assessment/AssessmentSettingsPage';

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
