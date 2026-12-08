-- The Stars anti-farm guard (DeviceFingerprintGranted) matched the client IP
-- exactly. An IPv6 subscriber controls a whole delegated prefix, so a farm
-- could rotate addresses and never match. Compare a lock key instead: the
-- host for IPv4, the /56 network for IPv6 (idea from gramsrv's startinggrant
-- NormalizeIP). Unparseable text falls back to itself, so a bad row can never
-- make the guard query fail.
CREATE OR REPLACE FUNCTION public.telesrv_ip_lock_key(raw text)
RETURNS text
LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
DECLARE
  addr inet;
BEGIN
  addr := btrim(raw)::inet;
  -- IPv4-mapped IPv6 (::ffff:a.b.c.d) is one IPv4 host, never a /56.
  IF family(addr) = 6 AND NOT (addr <<= '::ffff:0:0/96'::inet) THEN
    RETURN host(network(set_masklen(addr, 56)));
  END IF;
  RETURN host(addr);
EXCEPTION WHEN others THEN
  RETURN btrim(raw);
END
$$;
