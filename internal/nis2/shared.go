package nis2

import "context"

// What the registers of the pack (internal/nis2reg) share with the
// incidents: one team and one set of contacts per organization.

// Contacts are who is warned for the organization: the incident team's
// contacts, or its administrators when the team has none.
func (s *Store) Contacts(ctx context.Context, org int) ([]int, error) {
	return s.contacts(ctx, &Incident{OrgID: org})
}

// IsPerson says whether the user belongs to the organization or to its
// incident team.
func (s *Store) IsPerson(ctx context.Context, org, userID int) bool {
	return s.isPerson(ctx, org, userID)
}

// CleanName is the file name as stored: no path, no control characters.
func CleanName(n string) string { return cleanName(n) }
