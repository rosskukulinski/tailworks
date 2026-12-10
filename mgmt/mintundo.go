package mgmt

import "context"

// mintLanded reports whether a mint commit that returned an error landed
// anyway (its context ran out during COMMIT): the object then holds keyID,
// and undoing the attempt would delete the object's own key. It reads on a
// context of its own, as the attempt's may be done (#776).
func (m *Mgmt) mintLanded(ctx context.Context, id, keyID string) bool {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mintFinishTimeout)
	defer cancel()
	o, err := m.store.GetObject(rctx, id)
	return err == nil && o.KeyID == keyID
}
