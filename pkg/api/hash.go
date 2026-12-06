package api

import (
	"encoding/json"
	"hash/fnv"
	"strconv"
)

// TemplateHash returns a short, stable hash of a pod template. Deployments use
// it to tell which replica set runs which version of the template.
func TemplateHash(t *PodTemplate) string {
	b, err := json.Marshal(t) // map keys are marshalled in sorted order
	if err != nil {
		panic(err)
	}
	h := fnv.New32a()
	_, _ = h.Write(b)
	return strconv.FormatUint(uint64(h.Sum32()), 36)
}

// Revision returns the rollout revision stored on a replica set.
func Revision(rs *ReplicaSet) int64 {
	v, err := strconv.ParseInt(rs.Metadata.Annotations[AnnotationRevision], 10, 64)
	if err != nil {
		return 0
	}
	return v
}
