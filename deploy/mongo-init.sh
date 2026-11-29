#!/bin/bash
# Runs once, when the database volume is first created: makes the lobby's own
# database user "fear" (read/write on fear_online only) with MONGO_APP_PASSWORD.
set -eu
mongosh --quiet fear_online --eval '
    db.createUser({
        user: "fear",
        pwd: process.env.MONGO_APP_PASSWORD,
        roles: [{role: "readWrite", db: "fear_online"}]
    });
'
