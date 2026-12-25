package facade4sportius

import (
	"context"
	"maps"
	"slices"

	sportius "github.com/sneat-co/sneat-ext-contracts/sportius"
	"github.com/sneat-co/sportius/backend/models4sportius"
)

// selfAssignableRoles are the roles a person may give themselves. Any other
// role says something about how the team or club is run, so another member has
// to confirm it. Some are not in the catalog for both kinds of space.
var selfAssignableRoles = []sportius.RoleID{
	sportius.RolePlayer,
	sportius.RoleParentGuardian,
	sportius.RoleSupporter,
	sportius.RoleVolunteer,
}

// RoleRequest is a member's request for roles that they may not give
// themselves.
type RoleRequest struct {
	ContactID   string            `json:"contactID"`
	UserID      string            `json:"userID"`
	DisplayName string            `json:"displayName"`
	RoleIDs     []sportius.RoleID `json:"roleIDs"`
}

// RoleRequestDecision approves or rejects one member's request. RoleIDs are
// the roles the deciding member was shown: if the request has changed since, the
// decision is refused rather than applied to roles that they did not see.
type RoleRequestDecision struct {
	ContactID string            `json:"contactID"`
	RoleIDs   []sportius.RoleID `json:"roleIDs"`
	Approve   bool              `json:"approve"`
}

// ListRoleRequests returns the undecided role requests of a team or club to its
// members, ordered by contact ID.
func (s *Service) ListRoleRequests(
	ctx context.Context, actorUserID string, kind sportius.SpaceKind, spaceID string,
) ([]RoleRequest, error) {
	space, err := s.memberRoleSpace(ctx, actorUserID, kind, spaceID)
	if err != nil {
		return nil, err
	}
	result := make([]RoleRequest, 0, len(space.requestedRoles))
	for _, contactID := range slices.Sorted(maps.Keys(space.participants)) {
		participant := space.participants[contactID]
		if roles := space.undecidedRoles(participant); len(roles) > 0 {
			result = append(result, RoleRequest{
				ContactID: contactID, UserID: participant.UserID, DisplayName: participant.DisplayName, RoleIDs: roles,
			})
		}
	}
	return result, nil
}

// DecideRoleRequest approves or rejects the roles a member asked for. Any member
// of the same team or club may decide, except the one who asked. Repeating a
// decision changes nothing.
func (s *Service) DecideRoleRequest(
	ctx context.Context, actorUserID string, kind sportius.SpaceKind, spaceID string, decision RoleRequestDecision,
) (sportius.Participant, error) {
	scope, err := roleScopeForKind(kind)
	if err != nil {
		return sportius.Participant{}, err
	}
	roles, err := validateRoles(decision.RoleIDs, scope)
	if err != nil {
		return sportius.Participant{}, err
	}
	if len(roles) == 0 {
		return sportius.Participant{}, invalidField("roleIDs", "the decided roles are required")
	}
	space, err := s.memberRoleSpace(ctx, actorUserID, kind, spaceID)
	if err != nil {
		return sportius.Participant{}, err
	}
	requester, ok := space.participants[decision.ContactID]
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
		stored, ok := getRoleSpace(writer, kind, spaceID)
		if !ok {
			return ErrNotFound
		}
		// The contact must still belong to the user checked above.
		if participant, ok = stored.participants[decision.ContactID]; !ok || participant.UserID != requester.UserID {
			return ErrNotFound
		}
		undecided := stored.undecidedRoles(participant)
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
			stored.participants[participant.ContactID] = participant
			stored.memberRoles[participant.UserID] = participant.RoleIDs
		}
		delete(stored.requestedRoles, participant.UserID)
		stored.save(writer)
		return nil
	})
	if err != nil {
		return sportius.Participant{}, mapRepositoryError(err)
	}
	return participant, nil
}

// roleSpace is the part of a team or club record that holds roles. Its maps are
// those of the record that save stores.
type roleSpace struct {
	participants   map[string]sportius.Participant
	memberRoles    map[string][]sportius.RoleID
	requestedRoles map[string][]sportius.RoleID
	save           func(RepositoryWriter)
}

func getRoleSpace(reader RepositoryReader, kind sportius.SpaceKind, spaceID string) (roleSpace, bool) {
	if kind == sportius.SpaceKindClub {
		club, ok := reader.GetClub(spaceID)
		return roleSpace{
			club.Participants, club.MemberRoles, club.RequestedRoles, func(writer RepositoryWriter) { writer.PutClub(club) },
		}, ok
	}
	team, ok := reader.GetTeam(spaceID)
	return roleSpace{
		team.Participants, team.MemberUserRoles, team.RequestedRoles, func(writer RepositoryWriter) { writer.PutTeam(team) },
	}, ok
}

// undecidedRoles returns the roles a participant asked for and has not been
// given in another way since.
func (space roleSpace) undecidedRoles(participant sportius.Participant) []sportius.RoleID {
	_, undecided := splitChosenRoles(space.requestedRoles[participant.UserID], participant.RoleIDs)
	return undecided
}

func (s *Service) memberRoleSpace(
	ctx context.Context, actorUserID string, kind sportius.SpaceKind, spaceID string,
) (space roleSpace, err error) {
	if err = validateActor(actorUserID); err != nil {
		return space, err
	}
	if _, err = roleScopeForKind(kind); err != nil {
		return space, err
	}
	if err = s.repository.View(ctx, func(reader RepositoryReader) error {
		var ok bool
		if space, ok = getRoleSpace(reader, kind, spaceID); !ok {
			return ErrNotFound
		}
		return nil
	}); err != nil {
		return space, mapRepositoryError(err)
	}
	access, err := s.core.GetSpaceAccess(ctx, actorUserID, spaceID)
	if err != nil {
		return space, coreFailure("sportius.error.access_check", err)
	}
	if !access.IsMember && !access.CanManage {
		return space, ErrForbidden
	}
	return space, nil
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
		requestRoles(team.RequestedRoles, userID, needApproval)
	}
	return mergeRoles(held, allowed)
}

// splitChosenRoles separates the roles that a person may take themselves, or
// that they were already given, from those that another member must approve.
func splitChosenRoles(chosen, given []sportius.RoleID) (allowed, needApproval []sportius.RoleID) {
	allowed = make([]sportius.RoleID, 0, len(chosen))
	for _, role := range chosen {
		if hasRole(selfAssignableRoles, role) || hasRole(given, role) {
			allowed = append(allowed, role)
		} else {
			needApproval = append(needApproval, role)
		}
	}
	return allowed, needApproval
}

func requestRoles(requested map[string][]sportius.RoleID, userID string, roles []sportius.RoleID) {
	if len(roles) > 0 {
		requested[userID] = mergeRoles(requested[userID], roles)
	}
}

// claimRoles returns the claimed participant with only the roles that the invitee
// gets by accepting, and records a request for the others. The inviter already
// approved the suggested ones, and the contact or the user may hold some.
func claimRoles(
	invitation sportius.Invitation, claimed sportius.Participant,
	participants map[string]sportius.Participant, memberRoles, requested map[string][]sportius.RoleID,
) sportius.Participant {
	given := mergeRoles(invitation.SuggestedRoleIDs, participants[claimed.ContactID].RoleIDs)
	given = mergeRoles(given, memberRoles[claimed.UserID])
	var needApproval []sportius.RoleID
	claimed.RoleIDs, needApproval = splitChosenRoles(claimed.RoleIDs, given)
	requestRoles(requested, claimed.UserID, needApproval)
	return claimed
}
