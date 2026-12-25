package facade4sportius

import (
	"context"
	"maps"
	"slices"

	sportius "github.com/sneat-co/sneat-ext-contracts/sportius"
	"github.com/sneat-co/sportius/backend/models4sportius"
)

// selfAssignableTeamRoles are the roles a person may give themselves. Any other
// role says something about the team's organisation, so another member has to
// confirm it.
var selfAssignableTeamRoles = []sportius.RoleID{
	sportius.RolePlayer,
	sportius.RoleParentGuardian,
	sportius.RoleSupporter,
	sportius.RoleVolunteer,
}

// TeamRoleRequest is a member's request for roles that they may not give
// themselves.
type TeamRoleRequest struct {
	ContactID   string            `json:"contactID"`
	UserID      string            `json:"userID"`
	DisplayName string            `json:"displayName"`
	RoleIDs     []sportius.RoleID `json:"roleIDs"`
}

// TeamRoleRequestDecision approves or rejects one member's request. RoleIDs are
// the roles the deciding member was shown: if the request has changed since, the
// decision is refused rather than applied to roles that they did not see.
type TeamRoleRequestDecision struct {
	ContactID string            `json:"contactID"`
	RoleIDs   []sportius.RoleID `json:"roleIDs"`
	Approve   bool              `json:"approve"`
}

// ListTeamRoleRequests returns the undecided role requests of a team to its
// members, ordered by contact ID.
func (s *Service) ListTeamRoleRequests(ctx context.Context, actorUserID, spaceID string) ([]TeamRoleRequest, error) {
	team, err := s.memberTeam(ctx, actorUserID, spaceID)
	if err != nil {
		return nil, err
	}
	result := make([]TeamRoleRequest, 0, len(team.RequestedRoles))
	for _, contactID := range slices.Sorted(maps.Keys(team.Participants)) {
		participant := team.Participants[contactID]
		if roles := undecidedRoles(team, participant); len(roles) > 0 {
			result = append(result, TeamRoleRequest{
				ContactID: contactID, UserID: participant.UserID, DisplayName: participant.DisplayName, RoleIDs: roles,
			})
		}
	}
	return result, nil
}

// DecideTeamRoleRequest approves or rejects the roles a member asked for. Any
// member of the team may decide, except the one who asked. Repeating a decision
// changes nothing.
func (s *Service) DecideTeamRoleRequest(
	ctx context.Context, actorUserID, spaceID string, decision TeamRoleRequestDecision,
) (sportius.Participant, error) {
	roles, err := validateRoles(decision.RoleIDs, sportius.RoleScopeTeam)
	if err != nil {
		return sportius.Participant{}, err
	}
	if len(roles) == 0 {
		return sportius.Participant{}, invalidField("roleIDs", "the decided roles are required")
	}
	team, err := s.memberTeam(ctx, actorUserID, spaceID)
	if err != nil {
		return sportius.Participant{}, err
	}
	requester, ok := team.Participants[decision.ContactID]
	if !ok || requester.UserID == "" {
		return sportius.Participant{}, notFound("contactID", ErrNotFound)
	}
	if requester.UserID == actorUserID {
		return sportius.Participant{}, ErrForbidden
	}
	access, err := s.core.GetSpaceAccess(ctx, requester.UserID, spaceID)
	if err != nil {
		return sportius.Participant{}, coreFailure("sportius.error.access_check", err)
	}
	if !access.IsMember {
		return sportius.Participant{}, notFound("contactID", ErrNotFound)
	}
	var participant sportius.Participant
	err = s.repository.Update(ctx, func(writer RepositoryWriter) error {
		stored, ok := writer.GetTeam(spaceID)
		if !ok {
			return ErrNotFound
		}
		// The contact must still belong to the user checked above.
		if participant, ok = stored.Participants[decision.ContactID]; !ok || participant.UserID != requester.UserID {
			return ErrNotFound
		}
		undecided := undecidedRoles(stored, participant)
		if len(undecided) == 0 {
			_, missing := splitChosenRoles(roles, participant.RoleIDs)
			if decision.Approve && len(missing) > 0 {
				return ErrNotFound // Somebody else rejected the request.
			}
			return nil
		}
		if !sameRoles(fingerprintRoles(undecided), fingerprintRoles(roles)) {
			return conflictf("the requested roles have changed")
		}
		if decision.Approve {
			participant.RoleIDs = mergeRoles(participant.RoleIDs, roles)
			stored.Participants[participant.ContactID] = participant
			stored.MemberUserRoles[participant.UserID] = participant.RoleIDs
		}
		delete(stored.RequestedRoles, participant.UserID)
		writer.PutTeam(stored)
		return nil
	})
	if err != nil {
		return sportius.Participant{}, mapRepositoryError(err)
	}
	return participant, nil
}

func (s *Service) memberTeam(ctx context.Context, actorUserID, spaceID string) (models4sportius.TeamRecord, error) {
	if err := validateActor(actorUserID); err != nil {
		return models4sportius.TeamRecord{}, err
	}
	team, err := s.getTeamRecord(ctx, spaceID)
	if err != nil {
		return models4sportius.TeamRecord{}, err
	}
	access, err := s.core.GetSpaceAccess(ctx, actorUserID, spaceID)
	if err != nil {
		return models4sportius.TeamRecord{}, coreFailure("sportius.error.access_check", err)
	}
	if !access.IsMember && !access.CanManage {
		return models4sportius.TeamRecord{}, ErrForbidden
	}
	return team, nil
}

// joinRoles returns the roles a joining user has from now on, and records a
// request for the chosen ones that need another member's approval. A manager
// needs no approval. A repeated command does not ask again, because the first
// request may have been rejected since.
func joinRoles(
	team *models4sportius.TeamRecord, userID, joinKey string, held, chosen []sportius.RoleID, canManage bool,
) []sportius.RoleID {
	if canManage {
		return mergeRoles(held, chosen)
	}
	allowed, needApproval := splitChosenRoles(chosen, held)
	if team.JoinCommandFingerprints[joinKey] == "" {
		requestRoles(team, userID, needApproval)
	}
	return mergeRoles(held, allowed)
}

// splitChosenRoles separates the roles that a person may take themselves, or
// that they were already given, from those that another member must approve.
func splitChosenRoles(chosen, given []sportius.RoleID) (allowed, needApproval []sportius.RoleID) {
	allowed = make([]sportius.RoleID, 0, len(chosen))
	for _, role := range chosen {
		if hasRole(selfAssignableTeamRoles, role) || hasRole(given, role) {
			allowed = append(allowed, role)
		} else {
			needApproval = append(needApproval, role)
		}
	}
	return allowed, needApproval
}

func requestRoles(team *models4sportius.TeamRecord, userID string, roles []sportius.RoleID) {
	if len(roles) > 0 {
		team.RequestedRoles[userID] = mergeRoles(team.RequestedRoles[userID], roles)
	}
}

// undecidedRoles returns the roles a participant asked for and has not been
// given in another way since.
func undecidedRoles(team models4sportius.TeamRecord, participant sportius.Participant) []sportius.RoleID {
	_, undecided := splitChosenRoles(team.RequestedRoles[participant.UserID], participant.RoleIDs)
	return undecided
}
