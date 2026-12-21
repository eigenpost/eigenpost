package auth

import "github.com/eigenpost/eigenpost/core/server/secrets"

// PushPrivateKeyColumn is where the sealed VAPID private key lives. The table
// holds one row, id 1.
var PushPrivateKeyColumn = secrets.Column{Table: "push_keys", Name: "private_key_encrypted", IDColumn: "id"}
