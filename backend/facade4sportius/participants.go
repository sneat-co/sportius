package facade4sportius

import (
	"context"
	"slices"
	"strings"

	sportius "github.com/sneat-co/sneat-ext-contracts/sportius"
	"github.com/sneat-co/sportius/backend/models4sportius"
)

func (s *Service) AddTeamPlayer(ctx context.Context, actorUserID, spaceID string, request sportius.AddPlayerRequest) (sportius.PlayerView, error) {
	roles := mergeRoles([]sportius.RoleID{sportius.RolePlayer}, request.RoleIDs)
	participant, err := s.addTeamParticipant(ctx, actorUserID, spaceID, request.RequestID, request.DisplayName, request.UserID, roles, "player")
	if err != nil {
		return sportius.PlayerView{}, err
	}
	return s.GetTeamPlayer(ctx, actorUserID, spaceID, participant.ContactID)
}

func (s *Service) AddTeamStaff(ctx context.Context, actorUserID, spaceID string, request sportius.AddStaffRequest) (sportius.Participant, error) {
	roles, err := validateRoles(request.RoleIDs, sportius.RoleScopeTeam)
	if err != nil {
		return sportius.Participant{}, err
	}
	if !rolesIncludeStaff(roles) {
		return sportius.Participant{}, invalidField("roleIDs", "at least one staff role is required")
	}
	return s.addTeamParticipant(ctx, actorUserID, spaceID, request.RequestID, request.DisplayName, request.UserID, roles, "staff")
}

func (s *Service) addTeamParticipant(
	ctx context.Context,
	actorUserID, spaceID, requestID, displayName, userID string,
	roles []sportius.RoleID,
	operation string,
) (sportius.Participant, error) {
	if err := validateActor(actorUserID); err != nil {
		return sportius.Participant{}, err
	}
	if err := validateRequestID(requestID); err != nil {
		return sportius.Participant{}, err
	}
	displayName, err := validateName("participant", displayName)
	if err != nil {
		return sportius.Participant{}, err
	}
	roles, err = validateRoles(roles, sportius.RoleScopeTeam)
	if err != nil {
		return sportius.Participant{}, err
	}
	team, err := s.managedTeam(ctx, actorUserID, spaceID)
	if err != nil {
		return sportius.Participant{}, err
	}
	idempotencyKey := commandRequestKey(operation, actorUserID, requestID)
	fingerprint := commandFingerprint(struct {
		Operation   string
		DisplayName string
		UserID      string
		RoleIDs     []sportius.RoleID
	}{
		Operation: operation, DisplayName: displayName, UserID: strings.TrimSpace(userID),
		RoleIDs: fingerprintRoles(roles),
	})
	if contactID := team.ParticipantRequests[idempotencyKey]; contactID != "" {
		if team.ParticipantRequestFingerprints[idempotencyKey] != fingerprint {
			return sportius.Participant{}, conflictf("request ID was already used with a different participant payload")
		}
		return team.Participants[contactID], nil
	}

	participant, err := s.createParticipant(ctx, CreateContactInput{
		RequestID:   idempotencyKey,
		SpaceID:     spaceID,
		DisplayName: displayName,
		UserID:      strings.TrimSpace(userID),
		ActorUserID: actorUserID,
	}, idempotencyKey+":member", roles, false)
	if err != nil {
		return sportius.Participant{}, err
	}
	if err = s.repository.Update(ctx, func(writer RepositoryWriter) error {
		stored, ok := writer.GetTeam(spaceID)
		if !ok {
			return ErrNotFound
		}
		if existingID := stored.ParticipantRequests[idempotencyKey]; existingID != "" {
			if stored.ParticipantRequestFingerprints[idempotencyKey] != fingerprint {
				return ErrConflict
			}
			participant = stored.Participants[existingID]
			return nil
		}
		putParticipant(stored.Participants, &participant, roles)
		stored.ParticipantRequests[idempotencyKey] = participant.ContactID
		stored.ParticipantRequestFingerprints[idempotencyKey] = fingerprint
		if participant.UserID != "" {
			stored.MemberUserRoles[participant.UserID] = mergeRoles(stored.MemberUserRoles[participant.UserID], roles)
		}
		writer.PutTeam(stored)
		return nil
	}); err != nil {
		return sportius.Participant{}, mapRepositoryError(err)
	}
	return participant, nil
}

// putParticipant stores an added participant. When the generic contact already
// takes part, the granted roles extend the ones it holds.
func putParticipant(participants map[string]sportius.Participant, participant *sportius.Participant, granted []sportius.RoleID) {
	participant.RoleIDs = mergeRoles(participants[participant.ContactID].RoleIDs, granted)
	participants[participant.ContactID] = *participant
}

func (s *Service) AddClubStaff(ctx context.Context, actorUserID, spaceID string, request sportius.AddStaffRequest) (sportius.Participant, error) {
	if err := validateActor(actorUserID); err != nil {
		return sportius.Participant{}, err
	}
	if err := validateRequestID(request.RequestID); err != nil {
		return sportius.Participant{}, err
	}
	displayName, err := validateName("staff", request.DisplayName)
	if err != nil {
		return sportius.Participant{}, err
	}
	roles, err := validateRoles(request.RoleIDs, sportius.RoleScopeClub)
	if err != nil {
		return sportius.Participant{}, err
	}
	if !rolesIncludeStaff(roles) {
		return sportius.Participant{}, invalidField("roleIDs", "at least one staff role is required")
	}
	club, err := s.managedClub(ctx, actorUserID, spaceID)
	if err != nil {
		return sportius.Participant{}, err
	}
	key := commandRequestKey("club-staff", actorUserID, request.RequestID)
	fingerprint := commandFingerprint(struct {
		DisplayName string
		UserID      string
		RoleIDs     []sportius.RoleID
	}{
		DisplayName: displayName, UserID: strings.TrimSpace(request.UserID),
		RoleIDs: fingerprintRoles(roles),
	})
	if contactID := club.ParticipantRequests[key]; contactID != "" {
		if club.ParticipantRequestFingerprints[key] != fingerprint {
			return sportius.Participant{}, conflictf("request ID was already used with a different staff payload")
		}
		return club.Participants[contactID], nil
	}
	participant, err := s.createParticipant(ctx, CreateContactInput{
		RequestID: key, SpaceID: spaceID, DisplayName: displayName,
		UserID: strings.TrimSpace(request.UserID), ActorUserID: actorUserID,
	}, key+":member", roles, false)
	if err != nil {
		return sportius.Participant{}, err
	}
	if err = s.repository.Update(ctx, func(writer RepositoryWriter) error {
		stored, ok := writer.GetClub(spaceID)
		if !ok {
			return ErrNotFound
		}
		if existingID := stored.ParticipantRequests[key]; existingID != "" {
			if stored.ParticipantRequestFingerprints[key] != fingerprint {
				return ErrConflict
			}
			participant = stored.Participants[existingID]
			return nil
		}
		putParticipant(stored.Participants, &participant, roles)
		if participant.UserID != "" {
			stored.MemberRoles[participant.UserID] = mergeRoles(stored.MemberRoles[participant.UserID], roles)
		}
		stored.ParticipantRequests[key] = participant.ContactID
		stored.ParticipantRequestFingerprints[key] = fingerprint
		writer.PutClub(stored)
		return nil
	}); err != nil {
		return sportius.Participant{}, mapRepositoryError(err)
	}
	return participant, nil
}

func (s *Service) GetTeamPlayer(ctx context.Context, actorUserID, spaceID, playerContactID string) (sportius.PlayerView, error) {
	if err := validateActor(actorUserID); err != nil {
		return sportius.PlayerView{}, err
	}
	access, err := s.core.GetSpaceAccess(ctx, actorUserID, spaceID)
	if err != nil {
		return sportius.PlayerView{}, coreFailure("sportius.error.access_check", err)
	}
	if !access.IsMember && !access.CanManage {
		return sportius.PlayerView{}, ErrForbidden
	}
	team, err := s.getTeamRecord(ctx, spaceID)
	if err != nil {
		return sportius.PlayerView{}, err
	}
	return playerView(team, playerContactID)
}

func (s *Service) ListTeamGuardians(ctx context.Context, actorUserID, spaceID string) ([]sportius.ContactBrief, error) {
	if err := validateActor(actorUserID); err != nil {
		return nil, err
	}
	team, err := s.managedTeam(ctx, actorUserID, spaceID)
	if err != nil {
		return nil, err
	}
	guardians := make([]sportius.ContactBrief, 0)
	for _, participant := range team.Participants {
		if !hasRole(participant.RoleIDs, sportius.RoleParentGuardian) {
			continue
		}
		guardians = append(guardians, sportius.ContactBrief{
			ContactID:   participant.ContactID,
			UserID:      participant.UserID,
			DisplayName: participant.DisplayName,
		})
	}
	sortByName(guardians, func(guardian sportius.ContactBrief) (string, string) {
		return strings.ToLower(guardian.DisplayName), guardian.ContactID
	})
	return guardians, nil
}

func (s *Service) LinkGuardian(
	ctx context.Context,
	actorUserID, spaceID, playerContactID string,
	request sportius.LinkGuardianRequest,
) (sportius.PlayerView, error) {
	if err := validateActor(actorUserID); err != nil {
		return sportius.PlayerView{}, err
	}
	if err := validateRequestID(request.RequestID); err != nil {
		return sportius.PlayerView{}, err
	}
	if strings.TrimSpace(playerContactID) == "" {
		return sportius.PlayerView{}, invalidField("playerContactID", "player contact ID is required")
	}
	relationshipRole := strings.TrimSpace(request.RelationshipRoleID)
	if relationshipRole == "" {
		return sportius.PlayerView{}, invalidField("relationshipRoleID", "guardian relationship role is required")
	}
	team, err := s.managedTeam(ctx, actorUserID, spaceID)
	if err != nil {
		return sportius.PlayerView{}, err
	}
	player, ok := team.Participants[playerContactID]
	if !ok || !hasRole(player.RoleIDs, sportius.RolePlayer) {
		return sportius.PlayerView{}, notFound("playerContactID", ErrNotFound)
	}
	idempotencyKey := commandRequestKey("guardian", actorUserID, request.RequestID)
	guardianID := strings.TrimSpace(request.GuardianContactID)
	displayName := strings.Join(strings.Fields(request.GuardianDisplayName), " ")
	fingerprint := commandFingerprint(struct {
		PlayerContactID   string
		GuardianContactID string
		DisplayName       string
		RelationshipRole  string
	}{
		PlayerContactID: playerContactID, GuardianContactID: guardianID,
		DisplayName: displayName, RelationshipRole: relationshipRole,
	})
	if team.GuardianRequests[idempotencyKey] != "" {
		if team.GuardianRequestFingerprints[idempotencyKey] != fingerprint {
			return sportius.PlayerView{}, conflictf("request ID was already used with a different guardian payload")
		}
		return playerView(team, playerContactID)
	}

	if guardianID == "" {
		displayName, err = validateName("guardian", displayName)
		if err != nil {
			return sportius.PlayerView{}, err
		}
		guardianID, err = s.core.CreateContact(ctx, CreateContactInput{
			RequestID: idempotencyKey, SpaceID: spaceID, DisplayName: displayName, ActorUserID: actorUserID,
		})
		if err != nil {
			return sportius.PlayerView{}, coreFailure("sportius.error.contact_create", err)
		}
	} else if existing, found := team.Participants[guardianID]; found && displayName == "" {
		displayName = existing.DisplayName
	}
	if guardianID == "" {
		return sportius.PlayerView{}, notFound("guardianContactID", ErrNotFound)
	}
	if displayName == "" {
		return sportius.PlayerView{}, invalidField("guardianDisplayName", "guardian display name is required for an unindexed contact")
	}
	if err = s.core.LinkContacts(ctx, LinkContactsInput{
		RequestID: idempotencyKey, SpaceID: spaceID, FromContactID: playerContactID,
		ToContactID: guardianID, RelationshipRole: relationshipRole, ActorUserID: actorUserID,
	}); err != nil {
		return sportius.PlayerView{}, coreFailure("sportius.error.guardian_link", err)
	}
	guardian := sportius.Participant{
		ContactID: guardianID, DisplayName: displayName,
		RoleIDs: []sportius.RoleID{sportius.RoleParentGuardian}, SpaceMember: false,
	}
	if err = s.repository.Update(ctx, func(writer RepositoryWriter) error {
		stored, ok := writer.GetTeam(spaceID)
		if !ok {
			return ErrNotFound
		}
		if stored.GuardianRequests[idempotencyKey] != "" {
			if stored.GuardianRequestFingerprints[idempotencyKey] != fingerprint {
				return ErrConflict
			}
			team = stored
			return nil
		}
		if existing, found := stored.Participants[guardianID]; found {
			guardian.UserID = existing.UserID
			guardian.RoleIDs = mergeRoles(existing.RoleIDs, guardian.RoleIDs)
			guardian.SpaceMember = existing.SpaceMember
		}
		stored.Participants[guardianID] = guardian
		stored.GuardianRequests[idempotencyKey] = guardianID
		stored.GuardianRequestFingerprints[idempotencyKey] = fingerprint
		link := models4sportius.GuardianLink{
			PlayerContactID: playerContactID, GuardianContactID: guardianID, RelationshipRoleID: relationshipRole,
		}
		if !slices.Contains(stored.GuardianLinks[playerContactID], link) {
			stored.GuardianLinks[playerContactID] = append(stored.GuardianLinks[playerContactID], link)
		}
		writer.PutTeam(stored)
		team = stored
		return nil
	}); err != nil {
		return sportius.PlayerView{}, mapRepositoryError(err)
	}
	return playerView(team, playerContactID)
}

func (s *Service) SetParticipantRoles(
	ctx context.Context,
	actorUserID string,
	kind sportius.SpaceKind,
	spaceID, contactID string,
	request sportius.SetParticipantRolesRequest,
) (sportius.Participant, error) {
	if err := validateActor(actorUserID); err != nil {
		return sportius.Participant{}, err
	}
	if err := validateRequestID(request.RequestID); err != nil {
		return sportius.Participant{}, err
	}
	if strings.TrimSpace(contactID) == "" {
		return sportius.Participant{}, invalidField("contactID", "participant contact ID is required")
	}
	requestKey := commandRequestKey("participant-roles", actorUserID, request.RequestID)
	switch kind {
	case sportius.SpaceKindTeam:
		roles, err := validateRoles(request.RoleIDs, sportius.RoleScopeTeam)
		if err != nil {
			return sportius.Participant{}, err
		}
		if _, err = s.managedTeam(ctx, actorUserID, spaceID); err != nil {
			return sportius.Participant{}, err
		}
		fingerprint := commandFingerprint(struct {
			Kind      sportius.SpaceKind
			SpaceID   string
			ContactID string
			RoleIDs   []sportius.RoleID
		}{
			Kind: kind, SpaceID: spaceID, ContactID: contactID, RoleIDs: fingerprintRoles(roles),
		})
		var participant sportius.Participant
		err = s.repository.Update(ctx, func(writer RepositoryWriter) error {
			team, ok := writer.GetTeam(spaceID)
			if !ok {
				return ErrNotFound
			}
			participant, ok = team.Participants[contactID]
			if !ok {
				return ErrNotFound
			}
			if existingFingerprint := team.RoleRequestFingerprints[requestKey]; existingFingerprint != "" {
				if existingFingerprint != fingerprint {
					return ErrConflict
				}
				return nil
			}
			participant.RoleIDs = roles
			team.Participants[contactID] = participant
			if participant.UserID != "" {
				team.MemberUserRoles[participant.UserID] = roles
			}
			team.RoleRequestFingerprints[requestKey] = fingerprint
			writer.PutTeam(team)
			return nil
		})
		if err != nil {
			return sportius.Participant{}, mapRepositoryError(err)
		}
		return participant, nil
	case sportius.SpaceKindClub:
		roles, err := validateRoles(request.RoleIDs, sportius.RoleScopeClub)
		if err != nil {
			return sportius.Participant{}, err
		}
		if _, err = s.managedClub(ctx, actorUserID, spaceID); err != nil {
			return sportius.Participant{}, err
		}
		fingerprint := commandFingerprint(struct {
			Kind      sportius.SpaceKind
			SpaceID   string
			ContactID string
			RoleIDs   []sportius.RoleID
		}{
			Kind: kind, SpaceID: spaceID, ContactID: contactID, RoleIDs: fingerprintRoles(roles),
		})
		var participant sportius.Participant
		err = s.repository.Update(ctx, func(writer RepositoryWriter) error {
			club, ok := writer.GetClub(spaceID)
			if !ok {
				return ErrNotFound
			}
			participant, ok = club.Participants[contactID]
			if !ok {
				return ErrNotFound
			}
			if existingFingerprint := club.RoleRequestFingerprints[requestKey]; existingFingerprint != "" {
				if existingFingerprint != fingerprint {
					return ErrConflict
				}
				return nil
			}
			participant.RoleIDs = roles
			club.Participants[contactID] = participant
			if participant.UserID != "" {
				club.MemberRoles[participant.UserID] = roles
			}
			club.RoleRequestFingerprints[requestKey] = fingerprint
			writer.PutClub(club)
			return nil
		})
		if err != nil {
			return sportius.Participant{}, mapRepositoryError(err)
		}
		return participant, nil
	default:
		return sportius.Participant{}, invalidField("kind", "unsupported participant space kind")
	}
}

func playerView(team models4sportius.TeamRecord, playerContactID string) (sportius.PlayerView, error) {
	player, ok := team.Participants[playerContactID]
	if !ok || !hasRole(player.RoleIDs, sportius.RolePlayer) {
		return sportius.PlayerView{}, notFound("playerContactID", ErrNotFound)
	}
	view := sportius.PlayerView{Player: player, Guardians: []sportius.GuardianLink{}}
	for _, link := range team.GuardianLinks[playerContactID] {
		guardian, ok := team.Participants[link.GuardianContactID]
		if !ok {
			continue
		}
		view.Guardians = append(view.Guardians, sportius.GuardianLink{
			Contact: sportius.ContactBrief{
				ContactID: guardian.ContactID, UserID: guardian.UserID, DisplayName: guardian.DisplayName,
			},
			RelationshipRoleID: link.RelationshipRoleID,
		})
	}
	return view, nil
}
