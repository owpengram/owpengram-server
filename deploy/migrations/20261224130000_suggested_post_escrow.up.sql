-- suggested-money: Stars escrow of paid suggested posts.
--
-- escrow_stars is the price reserved from the payer when the post was
-- approved. The payer's stars_transactions row (key
-- suggested_post:<monoforum>:<message>:escrow) is the reservation; it is
-- closed by exactly one refund row (:refund) or one channel payout row
-- (:payout). Rows approved before this migration were approved for free and
-- keep 0, so the lifecycle worker never pays out or refunds Stars that were
-- never taken.
ALTER TABLE public.suggested_post_approvals
    ADD COLUMN escrow_stars bigint NOT NULL DEFAULT 0;

ALTER TABLE public.suggested_post_approvals
    ADD CONSTRAINT suggested_post_approvals_escrow_check CHECK (
        escrow_stars >= 0 AND (escrow_stars = 0 OR price_kind = 'stars')
    );
