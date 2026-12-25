package facade4sportius

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	sportius "github.com/sneat-co/sneat-ext-contracts/sportius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/sportius/backend/models4sportius"
)

func requireError(t *testing.T, err, want error, text string) {
	t.Helper()
	if !errors.Is(err, want) || !strings.Contains(err.Error(), text) {
		t.Fatalf("error = %v, want %v mentioning %q", err, want, text)
	}
}

func mutated[T any](valid T, mutate func(*T)) T {
	mutate(&valid)
	return valid
}

var (
	validCreateTeam = sportius.CreateTeamRequest{RequestID: "rule", Name: "Rule Team", SportID: sportius.SportRugby}
	validCreateClub = sportius.CreateClubRequest{RequestID: "rule", Name: "Rule Club"}
	validInvitation = sportius.CreateInvitationRequest{
		RequestID: "rule", SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, InviteeDisplayName: "Rule Invitee",
	}
	validGuardian = sportius.LinkGuardianRequest{RequestID: "rule", GuardianDisplayName: "Rule Guardian", RelationshipRoleID: "parent"}
	validStaff    = sportius.AddStaffRequest{RequestID: "rule", DisplayName: "Rule Staff", RoleIDs: roleIDs(sportius.RoleCoach)}
	validRoles    = sportius.SetParticipantRolesRequest{RequestID: "rule", RoleIDs: roleIDs(sportius.RoleCoach)}
)

func TestCommandsRejectInvalidRequests(t *testing.T) {
	createTeamWith := func(mutate func(*sportius.CreateTeamRequest)) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.CreateTeam(ctx, "owner", mutated(validCreateTeam, mutate)))
		}
	}
	createClubWith := func(mutate func(*sportius.CreateClubRequest)) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.CreateClub(ctx, "owner", mutated(validCreateClub, mutate)))
		}
	}
	updateTeam := func(request sportius.UpdateTeamRequest) command {
		request.RequestID = "rule"
		return func(ctx context.Context, s *Service) error {
			return ran(s.UpdateTeam(ctx, "owner", worldTeam, request))
		}
	}
	updateClub := func(request sportius.UpdateClubRequest) command {
		request.RequestID = "rule"
		return func(ctx context.Context, s *Service) error {
			return ran(s.UpdateClub(ctx, "owner", worldClub, request))
		}
	}
	inviteWith := func(mutate func(*sportius.CreateInvitationRequest)) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.CreateInvitation(ctx, "owner", mutated(validInvitation, mutate)))
		}
	}
	guardianOf := func(player string, mutate func(*sportius.LinkGuardianRequest)) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.LinkGuardian(ctx, "owner", worldTeam, player, mutated(validGuardian, mutate)))
		}
	}
	teamStaffWith := func(mutate func(*sportius.AddStaffRequest)) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.AddTeamStaff(ctx, "owner", worldTeam, mutated(validStaff, mutate)))
		}
	}
	clubStaffWith := func(mutate func(*sportius.AddStaffRequest)) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.AddClubStaff(ctx, "owner", worldClub, mutated(validStaff, mutate)))
		}
	}
	setRoles := func(kind sportius.SpaceKind, spaceID, contactID string, roles ...sportius.RoleID) command {
		return func(ctx context.Context, s *Service) error {
			return ran(s.SetParticipantRoles(ctx, "owner", kind, spaceID, contactID,
				sportius.SetParticipantRolesRequest{RequestID: "rule", RoleIDs: roles}))
		}
	}
	teamAt := func(point sportius.GeoPoint) command {
		return createTeamWith(func(r *sportius.CreateTeamRequest) { r.Location = &sportius.LocationHint{Point: &point} })
	}
	teamAged := func(minAge, maxAge *int) command {
		return createTeamWith(func(r *sportius.CreateTeamRequest) { r.Age = &sportius.AgeRange{MinAge: minAge, MaxAge: maxAge} })
	}
	badLocation := &sportius.LocationHint{Point: &sportius.GeoPoint{Latitude: 91}}
	badMedia := &sportius.MediaRef{Kind: "photo"}
	badSports := []sportius.SportID{"chess"}
	tests := map[string]struct {
		run  command
		want error
		text string
	}{
		"profile sport": {func(ctx context.Context, s *Service) error {
			return ran(s.PutPersonalSport(ctx, "owner", "chess", sportius.PutPersonalSportRequest{}))
		}, ErrInvalid, `unsupported sport "chess"`},
		"profile visibility": {func(ctx context.Context, s *Service) error {
			return ran(s.PutPersonalSport(ctx, "owner", sportius.SportRugby, sportius.PutPersonalSportRequest{Visibility: "friends"}))
		}, ErrInvalid, `unsupported profile visibility "friends"`},
		"deleted profile sport": {func(ctx context.Context, s *Service) error {
			return ran(s.DeletePersonalSport(ctx, "owner", "chess"))
		}, ErrInvalid, `unsupported sport "chess"`},
		"team search without a name": {func(ctx context.Context, s *Service) error {
			return ran(s.SearchTeams(ctx, "owner", sportius.SearchRequest{Name: " - "}))
		}, ErrInvalid, "team name is required"},
		"team search by unknown sport": {func(ctx context.Context, s *Service) error {
			return ran(s.SearchTeams(ctx, "owner", sportius.SearchRequest{Name: "x", SportID: "chess"}))
		}, ErrInvalid, `unsupported sport "chess"`},
		"club search without a name": {func(ctx context.Context, s *Service) error {
			return ran(s.SearchClubs(ctx, "owner", sportius.SearchRequest{}))
		}, ErrInvalid, "club name is required"},
		"club search by unknown sport": {func(ctx context.Context, s *Service) error {
			return ran(s.SearchClubs(ctx, "owner", sportius.SearchRequest{Name: "x", SportID: "chess"}))
		}, ErrInvalid, `unsupported sport "chess"`},
		"no team space": {func(ctx context.Context, s *Service) error { return ran(s.GetTeam(ctx, "owner", " ")) }, ErrInvalid, "team space ID is required"},
		"no club space": {func(ctx context.Context, s *Service) error { return ran(s.GetClub(ctx, "owner", " ")) }, ErrInvalid, "club space ID is required"},
		"no team to update": {func(ctx context.Context, s *Service) error {
			return ran(s.UpdateTeam(ctx, "owner", "", sportius.UpdateTeamRequest{RequestID: "rule"}))
		}, ErrInvalid, "team space ID is required"},
		"no club to update": {func(ctx context.Context, s *Service) error {
			return ran(s.UpdateClub(ctx, "owner", "", sportius.UpdateClubRequest{RequestID: "rule"}))
		}, ErrInvalid, "club space ID is required"},
		"unknown team": {func(ctx context.Context, s *Service) error { return ran(s.GetTeam(ctx, "owner", "absent")) }, ErrNotFound, `team "absent"`},
		"unknown club": {func(ctx context.Context, s *Service) error { return ran(s.GetClub(ctx, "owner", "absent")) }, ErrNotFound, `club "absent"`},

		"request ID too long": {createTeamWith(func(r *sportius.CreateTeamRequest) { r.RequestID = strings.Repeat("x", 201) }), ErrInvalid, "request ID is too long"},
		"team name missing":   {createTeamWith(func(r *sportius.CreateTeamRequest) { r.Name = " " }), ErrInvalid, "team name is required"},
		"team name too long":  {createTeamWith(func(r *sportius.CreateTeamRequest) { r.Name = strings.Repeat("é", 161) }), ErrInvalid, "team name is too long"},
		"team sport":          {createTeamWith(func(r *sportius.CreateTeamRequest) { r.SportID = "" }), ErrInvalid, `unsupported sport ""`},
		"team creator role":   {createTeamWith(func(r *sportius.CreateTeamRequest) { r.CreatorRoleIDs = roleIDs("mascot") }), ErrInvalid, `unsupported role "mascot"`},
		"team gender":         {createTeamWith(func(r *sportius.CreateTeamRequest) { r.Gender = "unknown" }), ErrInvalid, `unsupported gender category "unknown"`},
		"team media":          {createTeamWith(func(r *sportius.CreateTeamRequest) { r.Media = badMedia }), ErrInvalid, "media file ID is required"},
		"team join policy":    {createTeamWith(func(r *sportius.CreateTeamRequest) { r.JoinPolicy = "lottery" }), ErrInvalid, `unsupported join policy "lottery"`},
		"team min age":        {teamAged(pointer(-1), nil), ErrInvalid, "minimum age must be between 0 and 120"},
		"team max age":        {teamAged(nil, pointer(121)), ErrInvalid, "maximum age must be between 0 and 120"},
		"team age order":      {teamAged(pointer(12), pointer(11)), ErrInvalid, "minimum age must not exceed maximum age"},
		"latitude":            {teamAt(sportius.GeoPoint{Latitude: -90.1}), ErrInvalid, "latitude must be between -90 and 90"},
		"longitude":           {teamAt(sportius.GeoPoint{Longitude: 180.1}), ErrInvalid, "longitude must be between -180 and 180"},
		"latitude NaN":        {teamAt(sportius.GeoPoint{Latitude: math.NaN()}), ErrInvalid, "latitude must be between -90 and 90"},
		"longitude NaN":       {teamAt(sportius.GeoPoint{Longitude: math.NaN()}), ErrInvalid, "longitude must be between -180 and 180"},

		"team age conflict":      {updateTeam(sportius.UpdateTeamRequest{ClearAge: true, Age: &sportius.AgeRange{}}), ErrInvalid, "(age)"},
		"team location conflict": {updateTeam(sportius.UpdateTeamRequest{ClearLocation: true, Location: &sportius.LocationHint{}}), ErrInvalid, "(location)"},
		"team media conflict":    {updateTeam(sportius.UpdateTeamRequest{ClearMedia: true, Media: &sportius.MediaRef{}}), ErrInvalid, "(media)"},
		"updated team name":      {updateTeam(sportius.UpdateTeamRequest{Name: pointer("")}), ErrInvalid, "team name is required"},
		"updated team sport":     {updateTeam(sportius.UpdateTeamRequest{SportID: pointer(sportius.SportID("chess"))}), ErrInvalid, `unsupported sport "chess"`},
		"updated team gender":    {updateTeam(sportius.UpdateTeamRequest{Gender: pointer(sportius.GenderCategory("unknown"))}), ErrInvalid, `unsupported gender category "unknown"`},
		"updated team age":       {updateTeam(sportius.UpdateTeamRequest{Age: &sportius.AgeRange{MinAge: pointer(121)}}), ErrInvalid, "minimum age must be between 0 and 120"},
		"updated team location":  {updateTeam(sportius.UpdateTeamRequest{Location: badLocation}), ErrInvalid, "latitude must be between -90 and 90"},
		"updated team media":     {updateTeam(sportius.UpdateTeamRequest{Media: badMedia}), ErrInvalid, "media file ID is required"},
		"updated team policy":    {updateTeam(sportius.UpdateTeamRequest{JoinPolicy: pointer(sportius.JoinPolicy("lottery"))}), ErrInvalid, `unsupported join policy "lottery"`},

		"join role": {func(ctx context.Context, s *Service) error {
			return ran(s.JoinTeam(ctx, "member", worldTeam, sportius.JoinTeamRequest{RequestID: "rule", RoleIDs: roleIDs(sportius.RoleTreasurer)}))
		}, ErrInvalid, `role "treasurer" is not valid for team scope`},

		"club name":         {createClubWith(func(r *sportius.CreateClubRequest) { r.Name = "" }), ErrInvalid, "club name is required"},
		"club main sport":   {createClubWith(func(r *sportius.CreateClubRequest) { r.PrimarySportID = "chess" }), ErrInvalid, `unsupported sport "chess"`},
		"club sports":       {createClubWith(func(r *sportius.CreateClubRequest) { r.SportIDs = badSports }), ErrInvalid, `unsupported sport "chess"`},
		"club creator role": {createClubWith(func(r *sportius.CreateClubRequest) { r.CreatorRoleIDs = roleIDs(sportius.RolePlayer) }), ErrInvalid, `role "player" is not valid for club scope`},
		"club location":     {createClubWith(func(r *sportius.CreateClubRequest) { r.Location = badLocation }), ErrInvalid, "latitude must be between -90 and 90"},
		"club media":        {createClubWith(func(r *sportius.CreateClubRequest) { r.Media = badMedia }), ErrInvalid, "media file ID is required"},

		"club main sport conflict": {updateClub(sportius.UpdateClubRequest{ClearPrimarySport: true, PrimarySportID: pointer(sportius.SportRugby)}), ErrInvalid, "(primarySportID)"},
		"club sports not replaced": {updateClub(sportius.UpdateClubRequest{SportIDs: []sportius.SportID{sportius.SportRugby}}), ErrInvalid, "(sportIDs)"},
		"club location conflict":   {updateClub(sportius.UpdateClubRequest{ClearLocation: true, Location: &sportius.LocationHint{}}), ErrInvalid, "(location)"},
		"club media conflict":      {updateClub(sportius.UpdateClubRequest{ClearMedia: true, Media: &sportius.MediaRef{}}), ErrInvalid, "(media)"},
		"updated club name":        {updateClub(sportius.UpdateClubRequest{Name: pointer("")}), ErrInvalid, "club name is required"},
		"updated club main sport":  {updateClub(sportius.UpdateClubRequest{PrimarySportID: pointer(sportius.SportID("chess"))}), ErrInvalid, `unsupported sport "chess"`},
		"updated club sports":      {updateClub(sportius.UpdateClubRequest{ReplaceSportIDs: true, SportIDs: badSports}), ErrInvalid, `unsupported sport "chess"`},
		"updated club location":    {updateClub(sportius.UpdateClubRequest{Location: badLocation}), ErrInvalid, "latitude must be between -90 and 90"},
		"updated club media":       {updateClub(sportius.UpdateClubRequest{Media: badMedia}), ErrInvalid, "media file ID is required"},

		"invitee name too long": {inviteWith(func(r *sportius.CreateInvitationRequest) { r.InviteeDisplayName = strings.Repeat("x", 161) }), ErrInvalid, "invitee name is too long"},
		"invitation kind":       {inviteWith(func(r *sportius.CreateInvitationRequest) { r.Kind = "league" }), ErrInvalid, `unsupported invitation space kind "league"`},
		"invitation role":       {inviteWith(func(r *sportius.CreateInvitationRequest) { r.SuggestedRoleIDs = roleIDs(sportius.RolePresident) }), ErrInvalid, `role "president" is not valid for team scope`},
		"invitation unknown contact": {inviteWith(func(r *sportius.CreateInvitationRequest) {
			r.InviteeDisplayName, r.ContactID = "", "absent"
		}), ErrNotFound, "(contactID)"},
		"invitation reused for another space": {inviteWith(func(r *sportius.CreateInvitationRequest) {
			r.RequestID, r.SpaceID = "world-team-invite", worldApprovalTeam
		}), ErrConflict, "already used for another invitation"},
		"invitation reused for another contact": {inviteWith(func(r *sportius.CreateInvitationRequest) {
			r.RequestID, r.InviteeDisplayName, r.ContactID = "world-team-invite", "", worldPlayer
		}), ErrConflict, "another invitation contact"},
		"invitation reused for another invitee": {inviteWith(func(r *sportius.CreateInvitationRequest) {
			r.RequestID = "world-team-invite"
		}), ErrConflict, "another invitee"},
		"invitation reused with other roles": {inviteWith(func(r *sportius.CreateInvitationRequest) {
			r.RequestID, r.InviteeDisplayName, r.SuggestedRoleIDs = "world-team-invite", "Ira Invitee", roleIDs(sportius.RoleCoach)
		}), ErrConflict, "different invitation roles"},
		"accepted role": {func(ctx context.Context, s *Service) error {
			return ran(s.AcceptInvitation(ctx, "member", worldTeamInvitation, sportius.AcceptInvitationRequest{
				RequestID: "rule", ClaimToken: "token-1", RoleIDs: roleIDs(sportius.RolePresident),
			}))
		}, ErrInvalid, `role "president" is not valid for team scope`},

		"player name": {func(ctx context.Context, s *Service) error {
			return ran(s.AddTeamPlayer(ctx, "owner", worldTeam, sportius.AddPlayerRequest{RequestID: "rule"}))
		}, ErrInvalid, "participant name is required"},
		"player role": {func(ctx context.Context, s *Service) error {
			return ran(s.AddTeamPlayer(ctx, "owner", worldTeam, sportius.AddPlayerRequest{RequestID: "rule", DisplayName: "x", RoleIDs: roleIDs("mascot")}))
		}, ErrInvalid, `unsupported role "mascot"`},
		"team staff role":     {teamStaffWith(func(r *sportius.AddStaffRequest) { r.RoleIDs = roleIDs(sportius.RolePresident) }), ErrInvalid, `role "president" is not valid for team scope`},
		"team staff no staff": {teamStaffWith(func(r *sportius.AddStaffRequest) { r.RoleIDs = roleIDs(sportius.RolePlayer) }), ErrInvalid, "(roleIDs)"},
		"club staff name":     {clubStaffWith(func(r *sportius.AddStaffRequest) { r.DisplayName = "" }), ErrInvalid, "staff name is required"},
		"club staff role":     {clubStaffWith(func(r *sportius.AddStaffRequest) { r.RoleIDs = roleIDs(sportius.RolePlayer) }), ErrInvalid, `role "player" is not valid for club scope`},
		"club staff no staff": {clubStaffWith(func(r *sportius.AddStaffRequest) { r.RoleIDs = roleIDs(sportius.RoleOther) }), ErrInvalid, "(roleIDs)"},

		"guardian of nobody":      {guardianOf(" ", func(*sportius.LinkGuardianRequest) {}), ErrInvalid, "(playerContactID)"},
		"guardian of a coach":     {guardianOf("contact-1", func(*sportius.LinkGuardianRequest) {}), ErrNotFound, "(playerContactID)"},
		"guardian relationship":   {guardianOf(worldPlayer, func(r *sportius.LinkGuardianRequest) { r.RelationshipRoleID = "" }), ErrInvalid, "(relationshipRoleID)"},
		"guardian name":           {guardianOf(worldPlayer, func(r *sportius.LinkGuardianRequest) { r.GuardianDisplayName = "" }), ErrInvalid, "guardian name is required"},
		"guardian unindexed name": {guardianOf(worldPlayer, func(r *sportius.LinkGuardianRequest) { r.GuardianDisplayName, r.GuardianContactID = "", "absent" }), ErrInvalid, "(guardianDisplayName)"},
		"player is a coach": {func(ctx context.Context, s *Service) error {
			return ran(s.GetTeamPlayer(ctx, "owner", worldTeam, "contact-1"))
		}, ErrNotFound, "(playerContactID)"},

		"roles of nobody":          {setRoles(sportius.SpaceKindTeam, worldTeam, ""), ErrInvalid, "(contactID)"},
		"roles kind":               {setRoles("league", worldTeam, worldPlayer), ErrInvalid, "(kind)"},
		"team roles":               {setRoles(sportius.SpaceKindTeam, worldTeam, worldPlayer, sportius.RolePresident), ErrInvalid, `role "president" is not valid for team scope`},
		"club roles":               {setRoles(sportius.SpaceKindClub, worldClub, "contact-2", sportius.RolePlayer), ErrInvalid, `role "player" is not valid for club scope`},
		"team roles of a stranger": {setRoles(sportius.SpaceKindTeam, worldTeam, "absent", sportius.RolePlayer), ErrNotFound, ""},
		"club roles of a stranger": {setRoles(sportius.SpaceKindClub, worldClub, "absent", sportius.RoleCoach), ErrNotFound, ""},

		"roster of nothing": {func(ctx context.Context, s *Service) error {
			return ran(s.ResolveTwoPlayerRoster(ctx, sportius.TwoPlayerRosterRequest{}))
		}, ErrInvalid, "(teamSpaceID)"},
	}
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	before := repository.state
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			requireError(t, test.run(context.Background(), service), test.want, test.text)
			requireState(t, "a rejected command", repository.state, before)
		})
	}
}

func TestCommandsRequireActorAndRequestID(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	ctx := context.Background()
	withRequestID := map[string]func(actor, requestID string) error{
		"CreateTeam": func(actor, id string) error {
			return ran(service.CreateTeam(ctx, actor, mutated(validCreateTeam, func(r *sportius.CreateTeamRequest) { r.RequestID = id })))
		},
		"UpdateTeam": func(actor, id string) error {
			return ran(service.UpdateTeam(ctx, actor, worldTeam, sportius.UpdateTeamRequest{RequestID: id}))
		},
		"JoinTeam": func(actor, id string) error {
			return ran(service.JoinTeam(ctx, actor, worldTeam, sportius.JoinTeamRequest{RequestID: id}))
		},
		"CreateClub": func(actor, id string) error {
			return ran(service.CreateClub(ctx, actor, mutated(validCreateClub, func(r *sportius.CreateClubRequest) { r.RequestID = id })))
		},
		"UpdateClub": func(actor, id string) error {
			return ran(service.UpdateClub(ctx, actor, worldClub, sportius.UpdateClubRequest{RequestID: id}))
		},
		"LinkTeamToClub": func(actor, id string) error {
			return ran(service.LinkTeamToClub(ctx, actor, sportius.LinkTeamToClubRequest{RequestID: id, TeamSpaceID: worldTeam, ClubSpaceID: worldClub}))
		},
		"CreateInvitation": func(actor, id string) error {
			return ran(service.CreateInvitation(ctx, actor, mutated(validInvitation, func(r *sportius.CreateInvitationRequest) { r.RequestID = id })))
		},
		"AcceptInvitation": func(actor, id string) error {
			return ran(service.AcceptInvitation(ctx, actor, worldTeamInvitation, sportius.AcceptInvitationRequest{RequestID: id, ClaimToken: "token-1"}))
		},
		"AddTeamPlayer": func(actor, id string) error {
			return ran(service.AddTeamPlayer(ctx, actor, worldTeam, sportius.AddPlayerRequest{RequestID: id, DisplayName: "x"}))
		},
		"AddClubStaff": func(actor, id string) error {
			return ran(service.AddClubStaff(ctx, actor, worldClub, mutated(validStaff, func(r *sportius.AddStaffRequest) { r.RequestID = id })))
		},
		"LinkGuardian": func(actor, id string) error {
			return ran(service.LinkGuardian(ctx, actor, worldTeam, worldPlayer, mutated(validGuardian, func(r *sportius.LinkGuardianRequest) { r.RequestID = id })))
		},
		"SetParticipantRoles": func(actor, id string) error {
			return ran(service.SetParticipantRoles(ctx, actor, sportius.SpaceKindTeam, worldTeam, worldPlayer,
				mutated(validRoles, func(r *sportius.SetParticipantRolesRequest) { r.RequestID = id })))
		},
	}
	actorOnly := map[string]func(actor string) error{
		"GetHome":            func(actor string) error { return ran(service.GetHome(ctx, actor)) },
		"GetPersonalProfile": func(actor string) error { return ran(service.GetPersonalProfile(ctx, actor)) },
		"PutPersonalSport": func(actor string) error {
			return ran(service.PutPersonalSport(ctx, actor, sportius.SportRugby, sportius.PutPersonalSportRequest{}))
		},
		"DeletePersonalSport": func(actor string) error { return ran(service.DeletePersonalSport(ctx, actor, sportius.SportRugby)) },
		"SearchTeams": func(actor string) error {
			return ran(service.SearchTeams(ctx, actor, sportius.SearchRequest{Name: "x"}))
		},
		"SearchClubs": func(actor string) error {
			return ran(service.SearchClubs(ctx, actor, sportius.SearchRequest{Name: "x"}))
		},
		"GetTeam": func(actor string) error { return ran(service.GetTeam(ctx, actor, worldTeam)) },
		"GetClub": func(actor string) error { return ran(service.GetClub(ctx, actor, worldClub)) },
		"GetInvitation": func(actor string) error {
			return ran(service.GetInvitation(ctx, actor, worldTeamInvitation, "token-1"))
		},
		"GetTeamPlayer":     func(actor string) error { return ran(service.GetTeamPlayer(ctx, actor, worldTeam, worldPlayer)) },
		"ListTeamGuardians": func(actor string) error { return ran(service.ListTeamGuardians(ctx, actor, worldTeam)) },
	}
	for name, run := range withRequestID {
		t.Run(name, func(t *testing.T) {
			requireError(t, run("owner", " "), ErrInvalid, "request ID is required")
			requireError(t, run(" ", "rule"), ErrInvalid, "authenticated actor user ID is required")
		})
	}
	for name, run := range actorOnly {
		t.Run(name, func(t *testing.T) {
			requireError(t, run(" "), ErrInvalid, "authenticated actor user ID is required")
		})
	}
}

func TestConstructorsRejectMissingDependencies(t *testing.T) {
	for want, construct := range map[string]func(){
		"facade4sportius.NewService: nil repository":     func() { NewService(nil, newFakeCorePort()) },
		"facade4sportius.NewService: nil core port":      func() { NewService(NewMemoryRepository(), nil) },
		"facade4sportius.NewServiceWithClock: nil clock": func() { NewServiceWithClock(NewMemoryRepository(), newFakeCorePort(), nil) },
		"facade4sportius.NewDalgoRepository: nil DB":     func() { NewDalgoRepository(nil) },
	} {
		t.Run(want, func(t *testing.T) {
			defer func() {
				if got := recover(); got != want {
					t.Fatalf("panic = %v, want %q", got, want)
				}
			}()
			construct()
		})
	}
}

func TestCommandFingerprintNeverCollidesOnUnencodableValues(t *testing.T) {
	defer func() {
		if got := fmt.Sprint(recover()); !strings.HasPrefix(got, "Sportius command fingerprint: ") {
			t.Fatalf("panic = %v", got)
		}
	}()
	commandFingerprint(math.NaN())
}

// The host ports can hand back malformed or contradictory data; none of it may
// reach the Sportius projection.
type corruptCore struct {
	*fakeCorePort
	spaceID         *string
	personalSpaceID *string
	contactID       *string
	contact         *CoreContact
	contactErr      error
	links           []CoreTeamClubLink
	invitation      *CoreInvitation
	resolution      func(CoreInvitationResolution) CoreInvitationResolution
	acceptErr       error
}

func (c corruptCore) CreateSpace(ctx context.Context, input CreateSpaceInput) (string, error) {
	if c.spaceID != nil {
		return *c.spaceID, nil
	}
	return c.fakeCorePort.CreateSpace(ctx, input)
}

func (c corruptCore) GetPersonalSpaceID(ctx context.Context, actorUserID string) (string, error) {
	if c.personalSpaceID != nil {
		return *c.personalSpaceID, nil
	}
	return c.fakeCorePort.GetPersonalSpaceID(ctx, actorUserID)
}

func (c corruptCore) CreateContact(ctx context.Context, input CreateContactInput) (string, error) {
	if c.contactID != nil {
		return *c.contactID, nil
	}
	return c.fakeCorePort.CreateContact(ctx, input)
}

func (c corruptCore) GetSpaceContact(ctx context.Context, input GetSpaceContactInput) (CoreContact, error) {
	if c.contactErr != nil {
		return CoreContact{}, c.contactErr
	}
	if c.contact != nil {
		return *c.contact, nil
	}
	return c.fakeCorePort.GetSpaceContact(ctx, input)
}

func (c corruptCore) ResolveTeamClubLinks(ctx context.Context, input ResolveTeamClubLinksInput) ([]CoreTeamClubLink, error) {
	if c.links != nil {
		return c.links, nil
	}
	return c.fakeCorePort.ResolveTeamClubLinks(ctx, input)
}

func (c corruptCore) CreateInvitation(ctx context.Context, input CoreInvitationInput) (CoreInvitation, error) {
	if c.invitation != nil {
		return *c.invitation, nil
	}
	return c.fakeCorePort.CreateInvitation(ctx, input)
}

func (c corruptCore) ResolveInvitation(ctx context.Context, input CoreResolveInvitationInput) (CoreInvitationResolution, error) {
	resolution, err := c.fakeCorePort.ResolveInvitation(ctx, input)
	if err == nil && c.resolution != nil {
		resolution = c.resolution(resolution)
	}
	return resolution, err
}

func (c corruptCore) AcceptInvitation(ctx context.Context, input CoreAcceptInvitationInput) (CoreInvitationClaim, error) {
	if c.acceptErr != nil {
		return CoreInvitationClaim{}, c.acceptErr
	}
	return c.fakeCorePort.AcceptInvitation(ctx, input)
}

func TestMalformedHostDataIsRejected(t *testing.T) {
	cases := commandCases()
	inviteContact := func(ctx context.Context, s *Service) error {
		return ran(s.CreateInvitation(ctx, "owner", mutated(validInvitation, func(r *sportius.CreateInvitationRequest) {
			r.InviteeDisplayName, r.ContactID = "", worldPlayer
		})))
	}
	const (
		retryable = sportius.ErrorCodeRetryable
		notFound  = sportius.ErrorCodeNotFound
		conflict  = sportius.ErrorCodeConflict
	)
	resolved := func(change func(*CoreInvitationResolution)) func(CoreInvitationResolution) CoreInvitationResolution {
		return func(resolution CoreInvitationResolution) CoreInvitationResolution {
			change(&resolution)
			return resolution
		}
	}
	accept, getInvitation := cases["AcceptTeamInvitation"].run, cases["GetTeamInvitation"].run
	tests := map[string]struct {
		core corruptCore
		run  command
		want sportius.ErrorCode
		text string // in the error or its cause
	}{
		"team without a space":       {corruptCore{spaceID: pointer(" ")}, cases["CreateTeam"].run, notFound, "(spaceID)"},
		"club without a space":       {corruptCore{spaceID: pointer(" ")}, cases["CreateClub"].run, notFound, "(spaceID)"},
		"no personal space":          {corruptCore{personalSpaceID: pointer(" ")}, cases["GetPersonalProfile"].run, retryable, "not-found"},
		"joiner without a contact":   {corruptCore{contactID: pointer("")}, cases["JoinOpenTeam"].run, notFound, "(contactID)"},
		"player without a contact":   {corruptCore{contactID: pointer("")}, cases["AddTeamPlayer"].run, notFound, "(contactID)"},
		"staff without a contact":    {corruptCore{contactID: pointer("")}, cases["AddClubStaff"].run, notFound, "(contactID)"},
		"guardian without a contact": {corruptCore{contactID: pointer("")}, cases["LinkGuardian"].run, notFound, "(guardianContactID)"},
		"invitee without a contact":  {corruptCore{contactID: pointer("")}, cases["CreateInvitation"].run, retryable, "not-found"},

		"forbidden contact":         {corruptCore{contactErr: fmt.Errorf("host: %w", ErrForbidden)}, inviteContact, sportius.ErrorCodeForbidden, ""},
		"another contact":           {corruptCore{contact: &CoreContact{ContactID: "other", DisplayName: "x"}}, inviteContact, retryable, `returned "other" for "contact-3"`},
		"nameless contact":          {corruptCore{contact: &CoreContact{ContactID: worldPlayer}}, inviteContact, retryable, "invitee name is required"},
		"invitation without an ID":  {corruptCore{invitation: &CoreInvitation{DeepLink: "x"}}, cases["CreateInvitation"].run, notFound, "(invitationID)"},
		"invitation without a link": {corruptCore{invitation: &CoreInvitation{InvitationID: "x"}}, cases["CreateInvitation"].run, notFound, "(invitationID)"},

		"two clubs of a team":         {corruptCore{links: make([]CoreTeamClubLink, 2)}, cases["GetTeam"].run, conflict, ""},
		"link of another team":        {corruptCore{links: []CoreTeamClubLink{{TeamSpaceID: "other", ClubSpaceID: worldClub}}}, cases["GetTeam"].run, conflict, ""},
		"link without a club":         {corruptCore{links: []CoreTeamClubLink{{TeamSpaceID: worldLinkedTeam}}}, cases["GetTeam"].run, conflict, ""},
		"link of another club":        {corruptCore{links: []CoreTeamClubLink{{TeamSpaceID: worldTeam, ClubSpaceID: "other"}}}, cases["GetClub"].run, conflict, "invalid authoritative club linkage"},
		"link without a team":         {corruptCore{links: []CoreTeamClubLink{{ClubSpaceID: worldClub}}}, cases["GetClub"].run, conflict, "invalid authoritative club linkage"},
		"linking over a foreign link": {corruptCore{links: []CoreTeamClubLink{{TeamSpaceID: "other", ClubSpaceID: worldClub}}}, cases["LinkTeamToClub"].run, conflict, ""},

		"viewed invitation of another space":    {corruptCore{resolution: resolved(func(r *CoreInvitationResolution) { r.SpaceID = "other" })}, getInvitation, retryable, "identity does not match"},
		"claimed invitation of another contact": {corruptCore{resolution: resolved(func(r *CoreInvitationResolution) { r.ContactID = "other" })}, accept, retryable, "identity does not match"},
		"joined by another invitation":          {corruptCore{resolution: resolved(func(r *CoreInvitationResolution) { r.InvitationID = "other" })}, cases["JoinByInvitation"].run, retryable, "identity does not match"},
		"unknown invitation status":             {corruptCore{resolution: resolved(func(r *CoreInvitationResolution) { r.Status = "lost" })}, getInvitation, retryable, `unsupported generic invitation status "lost"`},
		"claimed by another user": {corruptCore{resolution: resolved(func(r *CoreInvitationResolution) {
			r.Status, r.Claim.UserID = sportius.InvitationStatusAccepted, "coach"
		})}, accept, conflict, ""},
		"claim of another contact": {corruptCore{resolution: resolved(func(r *CoreInvitationResolution) {
			r.Status, r.Claim = sportius.InvitationStatusAccepted, CoreInvitationClaim{UserID: "member", ContactID: "other"}
		})}, accept, retryable, `claimed contact "other"`},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repository := NewMemoryRepository()
			test.core.fakeCorePort = seedWorld(t, repository)
			err := test.run(context.Background(), NewService(repository, test.core))
			var contractError *sportius.Error
			if !errors.As(err, &contractError) || contractError.Code != test.want {
				t.Fatalf("error = %v, want code %q", err, test.want)
			}
			if !strings.Contains(fmt.Sprint(err, " ", contractError.Cause), test.text) {
				t.Fatalf("error = %v (%v), want mention of %q", err, contractError.Cause, test.text)
			}
		})
	}
}

// Once the host refuses an acceptance, its current invitation state decides
// what the user is told.
func TestRefusedAcceptanceIsExplainedByTheCurrentInvitation(t *testing.T) {
	refused := errors.New("host refused")
	statusOf := func(status sportius.InvitationStatus, userID string) func(*CoreInvitationResolution) {
		return func(resolution *CoreInvitationResolution) {
			resolution.Status = status
			resolution.Claim = CoreInvitationClaim{ContactID: resolution.ContactID, UserID: userID, DisplayName: "Morgan"}
		}
	}
	for name, test := range map[string]struct {
		acceptErr error
		latest    func(*CoreInvitationResolution)
		want      error
	}{
		"still pending":          {refused, statusOf(sportius.InvitationStatusPending, ""), refused},
		"not allowed":            {ErrForbidden, statusOf(sportius.InvitationStatusPending, ""), ErrForbidden},
		"contended":              {ErrConflict, statusOf(sportius.InvitationStatusPending, ""), ErrForbidden},
		"expired":                {refused, statusOf(sportius.InvitationStatusExpired, ""), ErrInvitationExpired},
		"revoked":                {refused, statusOf(sportius.InvitationStatusRevoked, ""), ErrConflict},
		"accepted by someone":    {refused, statusOf(sportius.InvitationStatusAccepted, "coach"), ErrConflict},
		"already accepted by me": {refused, statusOf(sportius.InvitationStatusAccepted, "member"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			repository := NewMemoryRepository()
			resolutions := 0
			core := corruptCore{fakeCorePort: seedWorld(t, repository), acceptErr: test.acceptErr}
			core.resolution = func(resolution CoreInvitationResolution) CoreInvitationResolution {
				if resolutions++; resolutions > 1 {
					test.latest(&resolution)
				}
				return resolution
			}
			err := commandCases()["AcceptTeamInvitation"].run(context.Background(), NewService(repository, core))
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			_, joined := storedTeam(t, repository, worldTeam).MemberUserRoles["member"]
			if joined != (test.want == nil) {
				t.Fatalf("joined = %v with error %v", joined, err)
			}
			wantStatus := sportius.InvitationStatusPending
			switch name {
			case "revoked":
				wantStatus = sportius.InvitationStatusRevoked
			case "already accepted by me":
				wantStatus = sportius.InvitationStatusAccepted
			}
			if got := repository.state.invitations[worldTeamInvitation].Status; got != wantStatus {
				t.Fatalf("stored invitation status = %q, want %q", got, wantStatus)
			}
		})
	}
	t.Run("state unavailable", func(t *testing.T) {
		repository := NewMemoryRepository()
		core := seedWorld(t, repository)
		resolutions := 0
		core.before = func(call string) error {
			if call == "ResolveInvitation" {
				resolutions++
			}
			if resolutions > 1 {
				return errInjected
			}
			return nil
		}
		err := commandCases()["AcceptTeamInvitation"].run(context.Background(),
			NewService(repository, corruptCore{fakeCorePort: core, acceptErr: refused}))
		requireError(t, err, refused, "sportius: retryable")
	})
	t.Run("identity changed", func(t *testing.T) {
		repository := NewMemoryRepository()
		resolutions := 0
		core := corruptCore{fakeCorePort: seedWorld(t, repository), acceptErr: refused}
		core.resolution = func(resolution CoreInvitationResolution) CoreInvitationResolution {
			if resolutions++; resolutions > 1 {
				resolution.SpaceID = "other"
			}
			return resolution
		}
		err := commandCases()["AcceptTeamInvitation"].run(context.Background(), NewService(repository, core))
		if errors.Is(err, refused) || err == nil || err.Error() != "sportius: retryable" {
			t.Fatalf("error = %v, want the identity mismatch", err)
		}
	})
}

func TestAcceptedInvitationBelongsToItsClaimant(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	accept := commandCases()["AcceptTeamInvitation"].run
	if err := accept(context.Background(), service); err != nil {
		t.Fatal(err)
	}
	_, err := service.AcceptInvitation(context.Background(), "coach", worldTeamInvitation, sportius.AcceptInvitationRequest{
		RequestID: "late", ClaimToken: "token-1",
	})
	requireError(t, err, ErrConflict, "")
	if _, joined := storedTeam(t, repository, worldTeam).MemberUserRoles["coach"]; joined {
		t.Fatal("a second user joined by a claimed invitation")
	}
}

func TestInvitationClaimWithoutNameKeepsTheInviteeName(t *testing.T) {
	repository := NewMemoryRepository()
	core := seedWorld(t, repository)
	contactID := core.invitationTargets[worldTeamInvitation].contactID
	core.acceptClaimOverride = &CoreInvitationClaim{ContactID: contactID, UserID: "member"}
	accept := commandCases()["AcceptTeamInvitation"].run

	changeStored(repository.state.invitations, worldTeamInvitation, func(record *models4sportius.InvitationRecord) {
		record.Invitation.InviteeDisplayName = ""
	})
	err := accept(context.Background(), NewService(repository, core))
	if err == nil || !strings.Contains(fmt.Sprint(errors.Unwrap(err)), "claim has no display name") {
		t.Fatalf("nameless claim error = %v", err)
	}

	changeStored(repository.state.invitations, worldTeamInvitation, func(record *models4sportius.InvitationRecord) {
		record.Invitation.InviteeDisplayName = "Ira  Invitee"
	})
	if err = accept(context.Background(), NewService(repository, core)); err != nil {
		t.Fatal(err)
	}
	if got := storedTeam(t, repository, worldTeam).Participants[contactID].DisplayName; got != "Ira Invitee" {
		t.Fatalf("participant name = %q", got)
	}
}

func changeStored[T any](records map[string]T, id string, change func(*T)) {
	records[id] = mutated(records[id], change)
}

func TestCorruptInvitationRecordsAreReported(t *testing.T) {
	cases := commandCases()
	for name, test := range map[string]struct {
		run    command
		change func(*models4sportius.InvitationRecord)
		want   sportius.ErrorCode
		text   string
	}{
		"viewed with unknown kind":   {cases["GetTeamInvitation"].run, func(r *models4sportius.InvitationRecord) { r.Invitation.Kind = "league" }, sportius.ErrorCodeValidation, "(kind)"},
		"accepted with unknown kind": {cases["AcceptTeamInvitation"].run, func(r *models4sportius.InvitationRecord) { r.Invitation.Kind = "league" }, sportius.ErrorCodeValidation, "(kind)"},
		"unreadable expiry":          {cases["GetTeamInvitation"].run, func(r *models4sportius.InvitationRecord) { r.ExpiresAt = "tomorrow" }, sportius.ErrorCodeRetryable, "parse expiry"},
		"accepted here only":         {cases["AcceptTeamInvitation"].run, func(r *models4sportius.InvitationRecord) { r.Status = sportius.InvitationStatusAccepted }, sportius.ErrorCodeRetryable, "pending after Sportius acceptance"},
	} {
		t.Run(name, func(t *testing.T) {
			repository := NewMemoryRepository()
			service := NewService(repository, seedWorld(t, repository))
			changeStored(repository.state.invitations, worldTeamInvitation, test.change)
			err := test.run(context.Background(), service)
			var contractError *sportius.Error
			if !errors.As(err, &contractError) || contractError.Code != test.want ||
				!strings.Contains(fmt.Sprint(err, " ", contractError.Cause), test.text) {
				t.Fatalf("error = %#v, want %q mentioning %q", err, test.want, test.text)
			}
		})
	}
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	_, err := service.getInvitationRecord(context.Background(), " ")
	requireError(t, err, ErrInvalid, "(invitationID)")
}

// Writes made by other commands between two steps of one command are honoured.
func TestCommandsNoticeInterferenceBeforeWriting(t *testing.T) {
	cases := commandCases()
	for name, test := range map[string]struct {
		run    command
		before int // step
		change func(*memoryState)
		want   error
	}{
		"team update reservation lost": {cases["UpdateTeam"].run, 5, func(s *memoryState) {
			changeStored(s.teams, worldTeam, func(r *models4sportius.TeamRecord) { r.UpdateRequestFingerprints = nil })
		}, ErrConflict},
		"club update reservation lost": {cases["UpdateClub"].run, 5, func(s *memoryState) {
			changeStored(s.clubs, worldClub, func(r *models4sportius.ClubRecord) { r.UpdateRequestFingerprints = nil })
		}, ErrConflict},
		"link request reused by another team": {cases["LinkTeamToClub"].run, 8, func(s *memoryState) {
			changeStored(s.teams, worldApprovalTeam, func(r *models4sportius.TeamRecord) {
				r.LinkRequestFingerprints = map[string]string{commandRequestKey("team-club-link", "owner", "new"): "other"}
			})
		}, ErrConflict},
		"invitation accepted by another user": {cases["AcceptTeamInvitation"].run, 4, func(s *memoryState) {
			changeStored(s.invitations, worldTeamInvitation, func(r *models4sportius.InvitationRecord) {
				r.Status, r.AcceptedByUserID = sportius.InvitationStatusAccepted, "coach"
			})
		}, ErrConflict},
		"invitation moved while joining": {cases["JoinByInvitation"].run, 8, func(s *memoryState) {
			changeStored(s.invitations, worldTeamInvitation, func(r *models4sportius.InvitationRecord) { r.Invitation.SpaceID = worldApprovalTeam })
		}, ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			repository := NewMemoryRepository()
			core := seedWorld(t, repository)
			counted := &steps{}
			counted.hook = func(step int, _ string) error {
				if step == test.before {
					test.change(&repository.state)
				}
				return nil
			}
			core.before = counted.next
			err := test.run(context.Background(), NewService(steppedRepository{repository, counted}, core))
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v; steps %q", err, test.want, counted.calls)
			}
		})
	}
}

func TestDalgoRepositoryStopsAfterAStorageFailure(t *testing.T) {
	db := &faultDB{DB: sneatcoretesting.NewInMemoryTestDB(), failAt: 1}
	err := NewDalgoRepository(db).Update(context.Background(), func(writer RepositoryWriter) error {
		if _, found := writer.GetTeam(worldTeam); found {
			t.Error("GetTeam found a record it could not read")
		}
		if got := len(writer.ListTeams()) + len(writer.ListClubs()) +
			len(writer.FindTeamSearchRecords(TeamSearchFilter{})) + len(writer.FindClubSearchRecords(ClubSearchFilter{})); got != 0 {
			t.Errorf("%d records after a storage failure", got)
		}
		if _, found := writer.FindInvitationByRequest("owner", "x"); found {
			t.Error("FindInvitationByRequest found a record after a storage failure")
		}
		writer.PutTeam(models4sportius.TeamRecord{Profile: sportius.TeamProfile{SpaceID: worldTeam}})
		return nil
	})
	requireError(t, err, errInjected, "")
	if len(db.calls) != 1 {
		t.Fatalf("storage used after a failure: %q", db.calls)
	}
}

func TestDalgoRepositoryViewCannotWrite(t *testing.T) {
	repository := NewDalgoRepository(sneatcoretesting.NewInMemoryTestDB())
	err := repository.View(context.Background(), func(reader RepositoryReader) error {
		reader.(RepositoryWriter).PutPersonalProfile(profileRecord("owner", sportius.SportRugby))
		return nil
	})
	requireError(t, err, ErrForbidden, "")
}

func TestMemoryRepositoryHonoursContextCancellation(t *testing.T) {
	repository := NewMemoryRepository()
	ctx, cancel := context.WithCancel(context.Background())
	put := func(writer RepositoryWriter) error {
		cancel()
		writer.PutPersonalProfile(profileRecord("owner", sportius.SportRugby))
		return nil
	}
	for name, run := range map[string]func() error{
		"cancelled during the update": func() error { return repository.Update(ctx, put) },
		"cancelled before the update": func() error { return repository.Update(ctx, put) },
		"cancelled before the view": func() error {
			cancel()
			return repository.View(ctx, func(RepositoryReader) error { t.Error("callback ran"); return nil })
		},
	} {
		err := run()
		var contractError *sportius.Error
		if !errors.Is(err, context.Canceled) || !errors.As(err, &contractError) || !contractError.Retryable {
			t.Fatalf("%s: error = %v, want a retryable cancellation", name, err)
		}
	}
	if len(repository.state.profiles) != 0 {
		t.Fatal("a cancelled update was committed")
	}
}

func TestUpdatesReplaceEveryOptionalField(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	ctx := context.Background()
	point := &sportius.GeoPoint{Latitude: -90, Longitude: 180}

	team, err := service.UpdateTeam(ctx, "owner", worldTeam, sportius.UpdateTeamRequest{
		RequestID: "all", SportID: pointer(sportius.SportHockey), JoinPolicy: pointer(sportius.JoinPolicyInviteOnly),
		Age:      &sportius.AgeRange{MinAge: pointer(0), MaxAge: pointer(120), Label: " all ages "},
		Location: &sportius.LocationHint{Locality: " New   Town ", CountryID: "ie", Point: point},
		Media:    &sportius.MediaRef{FileID: " file "},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := sportius.TeamProfile{
		SpaceID: worldTeam, Name: "World Team", SportID: sportius.SportHockey, Gender: sportius.GenderUnspecified,
		JoinPolicy: sportius.JoinPolicyInviteOnly,
		Age:        &sportius.AgeRange{MinAge: pointer(0), MaxAge: pointer(120), Label: "all ages"},
		Location:   &sportius.LocationHint{Locality: "New Town", CountryID: "IE", Point: point},
		Media:      &sportius.MediaRef{FileID: "file", Kind: "photo"},
	}
	if !reflect.DeepEqual(team.Profile, want) {
		t.Fatalf("team profile = %+v, want %+v", team.Profile, want)
	}
	club, err := service.UpdateClub(ctx, "owner", worldClub, sportius.UpdateClubRequest{
		RequestID: "all", Location: &sportius.LocationHint{TogetheredSpotID: " spot "}, Media: &sportius.MediaRef{FileID: "file", Kind: "logo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(club.Profile.Location, &sportius.LocationHint{TogetheredSpotID: "spot"}) ||
		!reflect.DeepEqual(club.Profile.Media, &sportius.MediaRef{FileID: "file", Kind: "logo"}) {
		t.Fatalf("club profile = %+v", club.Profile)
	}

	// Values that carry nothing are stored as absent.
	team, err = service.UpdateTeam(ctx, "owner", worldTeam, sportius.UpdateTeamRequest{
		RequestID: "blank", Age: &sportius.AgeRange{Label: " "}, Location: &sportius.LocationHint{Region: " "}, Media: &sportius.MediaRef{FileID: " "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if team.Profile.Age != nil || team.Profile.Location != nil || team.Profile.Media != nil {
		t.Fatalf("blank values were stored: %+v", team.Profile)
	}
}

func TestAddedRolesExtendAnExistingParticipant(t *testing.T) {
	repository := NewMemoryRepository()
	core := seedWorld(t, repository)
	ctx := context.Background()
	// The host answers with the contacts it already holds for the owner.
	team, err := NewService(repository, corruptCore{fakeCorePort: core, contactID: pointer("contact-1")}).AddTeamPlayer(ctx, "owner", worldTeam,
		sportius.AddPlayerRequest{RequestID: "playing-coach", DisplayName: "Alex Owner", UserID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if want := roleIDs(sportius.RoleCoach, sportius.RolePlayer); !reflect.DeepEqual(team.Player.RoleIDs, want) {
		t.Fatalf("playing coach roles = %v, want %v", team.Player.RoleIDs, want)
	}
	staff, err := NewService(repository, corruptCore{fakeCorePort: core, contactID: pointer("contact-2")}).AddClubStaff(ctx, "owner", worldClub,
		sportius.AddStaffRequest{RequestID: "second-role", DisplayName: "Alex Owner", UserID: "owner", RoleIDs: roleIDs(sportius.RoleTreasurer)})
	if err != nil {
		t.Fatal(err)
	}
	if want := roleIDs(sportius.RolePresident, sportius.RoleTreasurer); !reflect.DeepEqual(staff.RoleIDs, want) {
		t.Fatalf("club staff roles = %v, want %v", staff.RoleIDs, want)
	}
}

func TestGuardianLinkedTwiceIsListedOnce(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	ctx := context.Background()
	link := func(requestID, relationship string) sportius.PlayerView {
		t.Helper()
		view, err := service.LinkGuardian(ctx, "owner", worldTeam, worldPlayer, sportius.LinkGuardianRequest{
			RequestID: requestID, GuardianContactID: worldGuardian, RelationshipRoleID: relationship,
		})
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	view := link("again", "parent")
	if len(view.Guardians) != 1 || view.Guardians[0].Contact.DisplayName != "Gale Guardian" {
		t.Fatalf("guardians after a repeated link = %+v", view.Guardians)
	}
	if view = link("as-carer", "carer"); len(view.Guardians) != 2 {
		t.Fatalf("guardians after a second relationship = %+v", view.Guardians)
	}
}

func TestClaimedGuardianContactTakesOverItsReferences(t *testing.T) {
	repository := NewMemoryRepository()
	core := seedWorld(t, repository)
	// The guardian already has an account and claims an invitation made for
	// another contact.
	changeStored(repository.state.teams, worldTeam, func(team *models4sportius.TeamRecord) {
		guardian := team.Participants[worldGuardian]
		guardian.UserID = "member"
		team.Participants[worldGuardian] = guardian
	})
	if err := commandCases()["AcceptTeamInvitation"].run(context.Background(), NewService(repository, core)); err != nil {
		t.Fatal(err)
	}
	team := storedTeam(t, repository, worldTeam)
	claimed := repository.state.invitations[worldTeamInvitation].Invitation.ContactID
	want := []models4sportius.GuardianLink{{PlayerContactID: worldPlayer, GuardianContactID: claimed, RelationshipRoleID: "parent"}}
	if !reflect.DeepEqual(team.GuardianLinks[worldPlayer], want) {
		t.Fatalf("guardian links = %+v, want %+v", team.GuardianLinks, want)
	}
	if _, stale := team.Participants[worldGuardian]; stale {
		t.Fatal("superseded guardian contact still takes part")
	}
}

func TestClubClaimSupersedesTheSameUsersOldContact(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	ctx := context.Background()
	old, err := service.AddClubStaff(ctx, "owner", worldClub, sportius.AddStaffRequest{
		RequestID: "old", DisplayName: "Morgan", UserID: "member", RoleIDs: roleIDs(sportius.RoleTreasurer),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = commandCases()["AcceptClubInvitation"].run(ctx, service); err != nil {
		t.Fatal(err)
	}
	club := repository.state.clubs[worldClub]
	claimed := repository.state.invitations[worldClubInvitation].Invitation.ContactID
	if _, stale := club.Participants[old.ContactID]; stale {
		t.Fatal("superseded contact still takes part")
	}
	if want := roleIDs(sportius.RoleTreasurer); !reflect.DeepEqual(club.Participants[claimed].RoleIDs, want) {
		t.Fatalf("claimed roles = %v, want %v", club.Participants[claimed].RoleIDs, want)
	}
	if got := club.ParticipantRequests[commandRequestKey("club-staff", "owner", "old")]; got != claimed {
		t.Fatalf("staff request points at %q, want %q", got, claimed)
	}
}

func TestInvitationIsPendingUntilItExpires(t *testing.T) {
	for name, test := range map[string]struct {
		now  time.Time
		want sportius.InvitationStatus
	}{
		"before": {time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Nanosecond), sportius.InvitationStatusPending},
		"at":     {time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), sportius.InvitationStatusExpired},
	} {
		t.Run(name, func(t *testing.T) {
			repository := NewMemoryRepository()
			core := seedWorld(t, repository)
			changeStored(repository.state.invitations, worldTeamInvitation, func(record *models4sportius.InvitationRecord) {
				record.ExpiresAt = "2026-01-01T00:00:00Z"
			})
			service := NewServiceWithClock(repository, core, func() time.Time { return test.now })
			view, err := service.GetInvitation(context.Background(), "member", worldTeamInvitation, "token-1")
			if err != nil || view.Status != test.want {
				t.Fatalf("status = %q, %v, want %q", view.Status, err, test.want)
			}
		})
	}
}

func TestHomeIgnoresSpacesItCannotShow(t *testing.T) {
	repository := NewMemoryRepository()
	core := homeCore{seedWorld(t, repository), []UserSportSpaceAccess{
		{SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, IsMember: true},
		{SpaceID: worldTeam, Kind: sportius.SpaceKindTeam, IsMember: true},
		{SpaceID: " ", Kind: sportius.SpaceKindTeam, IsMember: true},
		{SpaceID: worldApprovalTeam, Kind: sportius.SpaceKindTeam},
		{SpaceID: "absent-team", Kind: sportius.SpaceKindTeam, IsMember: true},
		{SpaceID: "absent-club", Kind: sportius.SpaceKindClub, IsMember: true},
		{SpaceID: worldClub, Kind: sportius.SpaceKindClub, CanManage: true},
	}}
	home, err := NewService(repository, core).GetHome(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	if len(home.Teams) != 1 || home.Teams[0].SpaceID != worldTeam || len(home.Clubs) != 1 || home.Clubs[0].SpaceID != worldClub {
		t.Fatalf("home = %+v", home)
	}
}

type homeCore struct {
	*fakeCorePort
	spaces []UserSportSpaceAccess
}

func (c homeCore) ListUserSportSpaces(context.Context, string) ([]UserSportSpaceAccess, error) {
	return c.spaces, nil
}

func TestClubViewSkipsRepeatedAndUnknownTeamLinks(t *testing.T) {
	repository := NewMemoryRepository()
	core := corruptCore{fakeCorePort: seedWorld(t, repository), links: []CoreTeamClubLink{
		{TeamSpaceID: worldLinkedTeam, ClubSpaceID: worldClub},
		{TeamSpaceID: worldLinkedTeam, ClubSpaceID: worldClub},
		{TeamSpaceID: "absent", ClubSpaceID: worldClub},
	}}
	club, err := NewService(repository, core).GetClub(context.Background(), "owner", worldClub)
	if err != nil {
		t.Fatal(err)
	}
	if len(club.Teams) != 1 || club.Teams[0].SpaceID != worldLinkedTeam {
		t.Fatalf("club teams = %+v", club.Teams)
	}
}

// Reading a club whose linkage did not change must not write to storage.
func TestClubViewWritesOnlyWhenLinkageChanged(t *testing.T) {
	db, core := seedDalgoWorld(t)
	service := NewService(NewDalgoRepository(db), core)
	writes := func() (count int) {
		t.Helper()
		db.calls = nil
		if _, err := service.GetClub(context.Background(), "owner", worldClub); err != nil {
			t.Fatal(err)
		}
		for _, call := range db.calls {
			if strings.HasPrefix(call, "tx.Set ") {
				count++
			}
		}
		return count
	}
	if got := writes(); got != 0 {
		t.Fatalf("unchanged club was written %d times", got)
	}
	core.spaceLinks = nil
	if got := writes(); got == 0 {
		t.Fatal("a removed linkage was not stored")
	}
}

func TestSearchFiltersAndOrder(t *testing.T) {
	for name, repository := range map[string]Repository{
		"memory": NewMemoryRepository(),
		"dalgo":  NewDalgoRepository(sneatcoretesting.NewInMemoryTestDB()),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			service := NewService(repository, newFakeCorePort())
			for i, team := range []struct {
				sport    sportius.SportID
				locality string
			}{{sportius.SportRugby, "Dublin"}, {sportius.SportHockey, "Dublin"}, {sportius.SportRugby, "Cork"}} {
				location := &sportius.LocationHint{Locality: team.locality}
				id := fmt.Sprint(i)
				if _, err := service.CreateTeam(ctx, "owner", sportius.CreateTeamRequest{
					RequestID: id, Name: "Rovers", SportID: team.sport, Location: location,
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := service.CreateClub(ctx, "owner", sportius.CreateClubRequest{
					RequestID: id, Name: "Rovers", SportIDs: []sportius.SportID{team.sport}, Location: location,
				}); err != nil {
					t.Fatal(err)
				}
			}
			for _, test := range []struct {
				request sportius.SearchRequest
				teams   []string
				clubs   []string
			}{
				{sportius.SearchRequest{Name: "ROVERS"}, []string{"team-1", "team-3", "team-5"}, []string{"club-2", "club-4", "club-6"}},
				{sportius.SearchRequest{Name: "Rovers", SportID: sportius.SportRugby}, []string{"team-1", "team-5"}, []string{"club-2", "club-6"}},
				{sportius.SearchRequest{Name: "Rovers", Locality: "dublin"}, []string{"team-1", "team-3"}, []string{"club-2", "club-4"}},
				{sportius.SearchRequest{Name: "Rovers", SportID: sportius.SportHockey, Locality: "Cork"}, nil, nil},
			} {
				teams, err := service.SearchTeams(ctx, "owner", test.request)
				if err != nil {
					t.Fatal(err)
				}
				clubs, err := service.SearchClubs(ctx, "owner", test.request)
				if err != nil {
					t.Fatal(err)
				}
				var teamIDs, clubIDs []string
				for _, team := range teams {
					teamIDs = append(teamIDs, team.SpaceID)
				}
				for _, club := range clubs {
					clubIDs = append(clubIDs, club.SpaceID)
				}
				if !reflect.DeepEqual(teamIDs, test.teams) || !reflect.DeepEqual(clubIDs, test.clubs) {
					t.Fatalf("search %+v found %v and %v, want %v and %v", test.request, teamIDs, clubIDs, test.teams, test.clubs)
				}
			}
		})
	}
}

func TestGuardiansAreListedByNameThenContact(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	changeStored(repository.state.teams, worldTeam, func(team *models4sportius.TeamRecord) {
		for id, name := range map[string]string{"b": "gale guardian", "a": "Gale Guardian", "z": "Ann"} {
			team.Participants[id] = sportius.Participant{ContactID: id, DisplayName: name, RoleIDs: roleIDs(sportius.RoleParentGuardian)}
		}
	})
	guardians, err := service.ListTeamGuardians(context.Background(), "owner", worldTeam)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, guardian := range guardians {
		ids = append(ids, guardian.ContactID)
	}
	if want := []string{"z", "a", "b", worldGuardian}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("guardians = %v, want %v", ids, want)
	}
}

func TestPlayerViewSkipsGuardiansWhoLeft(t *testing.T) {
	repository := NewMemoryRepository()
	service := NewService(repository, seedWorld(t, repository))
	delete(repository.state.teams[worldTeam].Participants, worldGuardian)
	view, err := service.GetTeamPlayer(context.Background(), "owner", worldTeam, worldPlayer)
	if err != nil || len(view.Guardians) != 0 {
		t.Fatalf("view = %+v, %v", view, err)
	}
}

func TestAggregatedMemberTakesTheFirstKnownName(t *testing.T) {
	members := make(map[string]sportius.Participant)
	addAggregatedParticipant(members, sportius.Participant{UserID: "u", ContactID: "a"})
	addAggregatedParticipant(members, sportius.Participant{UserID: "u", ContactID: "b", DisplayName: "Una", SpaceMember: true})
	addAggregatedParticipant(members, sportius.Participant{UserID: "u", ContactID: "c", DisplayName: "Other"})
	if got := members["user:u"]; got.ContactID != "a" || got.DisplayName != "Una" || !got.SpaceMember {
		t.Fatalf("aggregated member = %+v", got)
	}
}

// A user holding several player contacts must not make the roster version
// change from one resolution to the next.
func TestTwoPlayerRosterIsStableForUsersWithSeveralContacts(t *testing.T) {
	repository := NewMemoryRepository()
	core := seedWorld(t, repository)
	core.spaceMembers[worldTeam]["member"] = true
	changeStored(repository.state.teams, worldTeam, func(team *models4sportius.TeamRecord) {
		for i := range 8 {
			id := fmt.Sprintf("player-%d", i)
			team.Participants[id] = sportius.Participant{
				ContactID: id, UserID: []string{"owner", "member"}[i%2], RoleIDs: roleIDs(sportius.RolePlayer), SpaceMember: true,
			}
		}
	})
	service := NewService(repository, core)
	request := sportius.TwoPlayerRosterRequest{TeamSpaceID: worldTeam}
	want := []sportius.TwoPlayerRosterMember{{UserID: "member", ContactID: "player-1"}, {UserID: "owner", ContactID: "player-0"}}
	for range 20 {
		snapshot, err := service.ResolveTwoPlayerRoster(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(snapshot.Players, want) {
			t.Fatalf("players = %+v, want %+v", snapshot.Players, want)
		}
		request.ExpectedVersion = snapshot.Version
	}
}

// An update that fails, or is cancelled on the way, leaves nothing behind.
func TestMemoryRepositoryRollsBackFailedUpdates(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		finish func(cancel func()) error
		want   error
	}{
		"completed": {finish: func(func()) error { return nil }},
		"refused":   {finish: func(func()) error { return ErrConflict }, want: ErrConflict},
		"cancelled": {finish: func(cancel func()) error { cancel(); return nil }, want: context.Canceled},
	} {
		repository := NewMemoryRepository()
		ctx, cancel := context.WithCancel(context.Background())
		err := repository.Update(ctx, func(tx RepositoryWriter) error {
			tx.PutTeam(models4sportius.TeamRecord{Profile: sportius.TeamProfile{SpaceID: "team-1"}})
			return tt.finish(cancel)
		})
		cancel()
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tt.want)
		}
		var stored bool
		if err = repository.View(context.Background(), func(tx RepositoryReader) error {
			_, stored = tx.GetTeam("team-1")
			return nil
		}); err != nil || stored != (tt.want == nil) {
			t.Errorf("%s: stored = %v, %v", name, stored, err)
		}
	}
}
