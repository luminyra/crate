package file

// The bounds of a multipart upload that every S3-compatible storage has.
const (
	MinPartSize = 5 << 20
	MaxPartSize = 5 << 30
	MaxParts    = 10_000
)

// Parts says how a file is cut: into Count parts of Size bytes, the last of
// which may be shorter. A file of one part is sent with a single request, and
// one of more as a multipart upload.
type Parts struct {
	Count int
	Size  int64
}

// Part is one part of a file: Size bytes from Offset. Numbers start at 1.
type Part struct {
	Number       int
	Offset, Size int64
}

// Cut cuts a file of size bytes: into one part up to single bytes, and else
// into parts of partSize, or of as many MiB more as it takes to need no more
// than MaxParts.
func Cut(size, single, partSize int64) Parts {
	if size <= single {
		return Parts{Count: 1, Size: size}
	}
	if least := (size + MaxParts - 1) / MaxParts; least > partSize {
		const mib = 1 << 20
		partSize = (least + mib - 1) / mib * mib
	}
	return Parts{Count: int((size + partSize - 1) / partSize), Size: partSize}
}

// parts returns how s was cut.
func (s State) parts() Parts {
	if !s.Multipart() {
		return Parts{Count: 1, Size: s.Size}
	}
	return Parts{Count: int((s.Size + s.PartSize - 1) / s.PartSize), Size: s.PartSize}
}

// Parts returns the number of parts of the file and the size of each but the
// last.
func (s State) Parts() (count int, size int64) {
	p := s.parts()
	return p.Count, p.Size
}

// Part returns part number of the file, and false when it has no such part.
func (s State) Part(number int) (Part, bool) {
	p := s.parts()
	if number < 1 || number > p.Count {
		return Part{}, false
	}
	offset := int64(number-1) * p.Size
	return Part{Number: number, Offset: offset, Size: min(p.Size, s.Size-offset)}, true
}
