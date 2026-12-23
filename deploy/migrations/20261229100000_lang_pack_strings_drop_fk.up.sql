-- The langpack seed writes ~1.5M lang_pack_strings rows with COPY on a fresh
-- server. The foreign key to lang_packs ran one lookup per copied row and was
-- about 40% of that load (17 s of 39 s on a 4-thread Windows laptop). It
-- guarded nothing the code does not already guarantee: every writer upserts
-- the lang_packs row first in the same transaction, and the only delete of a
-- lang_packs row removes its strings right before it.
ALTER TABLE public.lang_pack_strings
    DROP CONSTRAINT IF EXISTS lang_pack_strings_lang_pack_lang_code_fkey;
