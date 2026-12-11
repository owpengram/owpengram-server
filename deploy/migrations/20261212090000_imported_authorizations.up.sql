-- auth.importAuthorization binds a secondary (media/file data-center) auth key
-- to the user that exported the authorization on its home connection. Until
-- now that binding only lived in the Router's in-memory auth cache, so it was
-- lost on every restart (AUTH_KEY_UNREGISTERED on upload.getFile) and the
-- unauthorized-orphan auth-key cleanup deleted those permanent keys as unused,
-- leaving clients stuck on ENCRYPTED_MESSAGE_INVALID when binding temp keys.
--
-- An imported authorization is NOT a session of its own (Telegram never lists
-- exported/imported keys in account.getAuthorizations), so it lives beside
-- public.authorizations instead of inside it: the sessions list, the update
-- retention floor, the authorization TTL sweep and server stats keep seeing
-- only real logins.
--
-- It is valid only while its parent login is: the parent authorization must
-- still exist for the same user with the exact created_at captured at import
-- time (every new login refreshes created_at). There is deliberately no FK to
-- authorizations: revocation paths first read the children to disconnect them
-- and then delete them; a child whose parent vanished through any other path
-- is inert because every reader checks parent liveness.
CREATE TABLE IF NOT EXISTS public.imported_authorizations (
    auth_key_id bigint NOT NULL,
    parent_auth_key_id bigint NOT NULL,
    user_id bigint NOT NULL,
    parent_created_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT imported_authorizations_pkey PRIMARY KEY (auth_key_id),
    CONSTRAINT imported_authorizations_auth_key_id_fkey FOREIGN KEY (auth_key_id)
        REFERENCES public.auth_keys(auth_key_id) ON DELETE CASCADE,
    CONSTRAINT imported_authorizations_user_id_fkey FOREIGN KEY (user_id)
        REFERENCES public.users(id) ON DELETE CASCADE,
    CONSTRAINT imported_authorizations_not_self CHECK (auth_key_id <> parent_auth_key_id)
);

CREATE INDEX IF NOT EXISTS imported_authorizations_parent_idx
    ON public.imported_authorizations (parent_auth_key_id);
