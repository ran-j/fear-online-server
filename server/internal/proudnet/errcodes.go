package proudnet

import (
	"errors"

	"go-service-template/internal/repositories"
	"go-service-template/internal/services"
)

// Failure reasons. Every Answer...Failed carries a u32 reason; the menu turns
// it into the Loki.strdb text "Z_Error_<reason>" (mp.gfx GetErrorMsg), so a
// real reason shows a real message instead of the generic one 0 gives. The
// numbers below are keys present in the English Loki.strdb.
const (
	reasonNone = 0

	reasonNotEnoughMoney   = 106      // You don't have enough Points or Cash to purchase this item.
	reasonNotReadyPage     = 101      // Cannot go to this page while in Ready mode.
	reasonCannotPurchase   = 55001    // Cannot Purchase.
	reasonLevelLimit       = 55002    // Cannot Purchase at Current Level.
	reasonItemMissing      = 55003    // Item Does Not Exist
	reasonNotSellable      = 55004    // This Item Cannot be Sold.
	reasonItemExpired      = 55005    // Item Experation Date is Unknown.
	reasonNotCarrying      = 55006    // Not Carrying This Item.
	reasonDeleteEquipped   = 55008    // Cannot Delete Equipped Item.
	reasonNoStorage        = 55009    // There is no Item Repository.
	reasonCannotUse        = 55010    // This Item Cannot be Used.
	reasonEquipError       = 55103    // Equip Error.
	reasonNotRepairable    = 55107    // Item Cannot be Repaired
	reasonCannotRepairNow  = 55108    // Cannot be Repaired
	reasonNotEnoughPoints  = 55327    // Not Enough Game Point.
	reasonMaterialFirst    = 55312    // Not Enough 1st Material. (+10 per material slot)
	reasonNoMission        = 53009    // There is no selected Mission
	reasonMissionDone      = 53010    // It's already completed.
	reasonNoRoom           = 54111    // That room does not exist.
	reasonWrongPassword    = 54109    // Incorrect password.
	reasonRoomFull         = 54112    // The game is full.
	reasonWrongRoomNumber  = 54108    // Wrong game number.
	reasonCannotJoin       = 54110    // Unable to join the game.
	reasonNoOpponents      = 54203    // Unable to start the game: No opposing team.
	reasonBadClanNameShape = 58033    // The clan name has to be minimum 2 letters to maximum 10 letters.
	reasonMarkNotChecked   = 58111    // Duplication check is not done.
	reasonNoRoomFound      = 54001    // Could not locate a suitable room to join.
	reasonHostFailed       = 54002    // Failed to host a game.
	reasonNotHost          = 54201    // You are not the game host.
	reasonNotWaiting       = 54113    // Status must be Waiting in order to change teams.
	reasonNoIntrude        = 54217    // Cannot join the game when the last round is playing.
	reasonNotInGame        = 54103    // You are not in a game.
	reasonNoOperationPlan  = 60015    // You have used all operation points.
	reasonNameInUse        = 50012    // This nickname is already in use.
	reasonBadName          = 52004    // Incorrect character name.
	reasonNoProfile        = 52001    // No user profile found.
	reasonUserNotFound     = 60001    // This player is currently offline or not existed in the game.
	reasonMailRecipient    = 12030001 // Could not send mail: The intended recipient could not be found.
	reasonGiftRecipient    = 12033001 // Could not send gift: The intended recipient could not be found.
	reasonMailTooLong      = 57007    // Failed to Send Mail. The Mail Content Was Too Long.
	reasonNoMail           = 12048001 // No mail to read.
	reasonNoGift           = 12054001 // No received gifts.
	reasonFriendNotFound   = 59007    // Request Friend's Nickname does not exist.
	reasonAlreadyFriends   = 4020004  // This player is already in your friends list.
	reasonFriendSelf       = 16507007 // Cannot send the friend request to yourself
	reasonFriendPending    = 16507004 // Friend request has already been sent.
	reasonNoFriendRequest  = 16511005 // No friend request has been received.
	reasonNotFriends       = 16518003 // You are not friends with this user.
	reasonClanNameTaken    = 58004    // The specified clan name already exists.
	reasonClanNotFound     = 58011    // Clan Does Not Exist.
	reasonInOtherClan      = 58008    // Cannot Create Clan, as Already a Member of Another Clan.
	reasonAlreadyApplied   = 58047    // You have already applied for admission to this clan.
	reasonNotClanMember    = 17029002 // Not a member of this clan.
	reasonNotClanMaster    = 58002    // Not a Clan Master.
	reasonNoMemberSelected = 58040    // There is no selected clan member.
	reasonNoApplicant      = 58043    // There is no selected applicant.
	reasonClanFull         = 58015    // Clan Registry Request Approval Failure.
	reasonNoApplication    = 58018    // Clan Registry Request Result Information Does Not Exist.
	reasonBadRank          = 58039    // Please select the rank to change.
	reasonBadState         = 50009    // The user's status is incorrect. (malformed or out-of-order request)
	reasonBadMark          = 58113    // Selected Clan mark is not able to use.
	reasonInvalidClanName  = 58031    // Invalid Clan Name.
	reasonInviteNoMember   = 17077004 // Clan member you are trying to invite does not exist.
	reasonInviteOffline    = 17077006 // Clan member you are trying to invite is not logged in.
	reasonFriendOffline    = 59002    // Requested User as a Friend is not Connected.
	reasonUserNotInPlay    = 56003    // That user is not in play.
	reasonBadMap           = 54403    // The game map number is incorrect.
	reasonMasterCantLeave  = 58021    // Failed to Clan Withdrawal.
	reasonMarkTaken        = 58113    // Selected Clan mark is not able to use.
	reasonClanTextTooLong  = 58022    // Failed to Change Clan Notification.
	reasonBadClanName      = 58031    // Invalid Clan Name.
)

var errorReasons = []struct {
	err    error
	reason uint32
}{
	{services.ErrInsufficientFunds, reasonNotEnoughMoney},
	{services.ErrLevelTooLow, reasonLevelLimit},
	{services.ErrItemUnknown, reasonItemMissing},
	{services.ErrItemNotForSale, reasonCannotPurchase},
	{services.ErrInventoryFull, reasonNoStorage},
	{services.ErrItemNotOwned, reasonNotCarrying},
	{services.ErrItemExpired, reasonItemExpired},
	{services.ErrItemNotResellable, reasonNotSellable},
	{services.ErrItemNotRepairable, reasonNotRepairable},
	{services.ErrNothingToRepair, reasonCannotRepairNow},
	{services.ErrItemInUse, reasonDeleteEquipped},
	{services.ErrItemUsedElsewhere, reasonCannotUse},
	{services.ErrPartNotCompatible, reasonEquipError},
	{services.ErrPerkSlotLocked, reasonEquipError},
	{services.ErrNotAPerk, reasonEquipError},
	{services.ErrNotACharacter, reasonEquipError},
	{services.ErrRecipeUnknown, reasonItemMissing},
	{services.ErrMaterialMissing, reasonMaterialFirst},
	{services.ErrConsumableMissing, reasonNotCarrying},
	{services.ErrNotGiftable, reasonCannotPurchase},
	{services.ErrCapsuleUnknown, reasonItemMissing},
	{services.ErrCapsuleEmpty, reasonCannotPurchase},
	{services.ErrMissionUnknown, reasonNoMission},
	{services.ErrMissionCleared, reasonMissionDone},
	{services.ErrNoTicket, reasonNoOperationPlan},
	{services.ErrNameTaken, reasonNameInUse},
	{repositories.ErrNameTaken, reasonNameInUse},
	{services.ErrNameNotAllowed, reasonBadName},
	{services.ErrPlayerNotFound, reasonNoProfile},
	{ErrUnknownPlayer, reasonUserNotFound},
	{services.ErrMailRecipient, reasonMailRecipient},
	{services.ErrMailToSelf, reasonMailRecipient},
	{services.ErrMailTooLong, reasonMailTooLong},
	{services.ErrMailNotFound, reasonNoMail},
	{services.ErrGiftReceived, reasonNoGift},
	{services.ErrFriendNotFound, reasonFriendNotFound},
	{services.ErrAlreadyFriends, reasonAlreadyFriends},
	{services.ErrFriendSelf, reasonFriendSelf},
	{services.ErrRequestPending, reasonFriendPending},
	{services.ErrRequestNotFound, reasonNoFriendRequest},
	{services.ErrFriendListMissing, reasonNotFriends},
	{services.ErrClanNameTaken, reasonClanNameTaken},
	{repositories.ErrClanExists, reasonClanNameTaken},
	{services.ErrClanNotFound, reasonClanNotFound},
	{services.ErrAlreadyInClan, reasonInOtherClan},
	{services.ErrAlreadyMember, reasonAlreadyApplied},
	{services.ErrNotInClan, reasonNotClanMember},
	{services.ErrNotAllowed, reasonNotClanMaster},
	{services.ErrMemberNotFound, reasonNoMemberSelected},
	{services.ErrApplicantNotFound, reasonNoApplicant},
	{services.ErrClanFull, reasonClanFull},
	{services.ErrNoApplication, reasonNoApplication},
	{services.ErrInvalidRank, reasonBadRank},
	{services.ErrMasterMustTransfer, reasonMasterCantLeave},
	{services.ErrMarkTaken, reasonMarkTaken},
	{services.ErrClanTextTooLong, reasonClanTextTooLong},
}

// reasonFor is the failure reason to send for err: its own code, or the
// generic "status is incorrect" one (code 0 has no text in Loki.strdb, so the
// client would show nothing).
func reasonFor(err error) uint32 {
	for _, e := range errorReasons {
		if errors.Is(err, e.err) {
			return e.reason
		}
	}
	return reasonBadState
}

// failWith answers id with err's reason.
func failWith(session *Session, id uint16, err error) error {
	return session.SendPlain(Message{ID: id, Body: appendUint32(nil, reasonFor(err))})
}
