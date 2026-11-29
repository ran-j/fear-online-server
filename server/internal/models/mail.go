package models

import "time"

// Mail is one letter or gift. A gift carries an item the receiver claims
// into their inventory.
type Mail struct {
	ID        uint64    `bson:"_id" json:"id"`
	Gift      bool      `bson:"gift" json:"gift"`
	FromID    string    `bson:"from_id" json:"fromId"`
	FromName  string    `bson:"from_name" json:"fromName"`
	ToID      string    `bson:"to_id" json:"toId"`
	ToName    string    `bson:"to_name" json:"toName"`
	Title     string    `bson:"title,omitempty" json:"title,omitempty"`
	Body      string    `bson:"body,omitempty" json:"body,omitempty"`
	ItemIndex uint32    `bson:"item_index,omitempty" json:"itemIndex,omitempty"`
	SentAt    time.Time `bson:"sent_at" json:"sentAt"`

	Read            bool `bson:"read" json:"read"`
	Received        bool `bson:"received" json:"received"`
	SenderDeleted   bool `bson:"sender_deleted" json:"senderDeleted"`
	ReceiverDeleted bool `bson:"receiver_deleted" json:"receiverDeleted"`
}
