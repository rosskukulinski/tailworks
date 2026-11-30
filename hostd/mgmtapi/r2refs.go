package mgmtapi

import (
	"context"
	"errors"

	v1 "github.com/rosskukulinski/tailworks/hostd/mgmtapi/v1"
)

// R2ReferencedBlobs asks which of ids (blob IDs this host holds for an
// R2 bucket) the bucket's index names: the R2 sweep (hostd/r2/sweep.go).
// No epoch: the answer is only about IDs the caller already has.
func (c *Client) R2ReferencedBlobs(ctx context.Context, tenantID, workload, bucket string, ids []string) ([]string, error) {
	resp, err := c.V1().R2ReferencedBlobsWithResponse(ctx, tenantID, workload, bucket, v1.R2BlobRefsQuery{Ids: ids})
	if err != nil {
		return nil, err
	}
	var out v1.R2BlobRefs
	if err := result(resp.HTTPResponse, resp.Body, &out); err != nil {
		return nil, err
	}
	if out.Referenced == nil {
		// Never read a missing list as "nothing is referenced": the
		// sweep would delete every blob asked about.
		return nil, errors.New("mgmtapi: R2ReferencedBlobs: answer without referenced")
	}
	return out.Referenced, nil
}
