package file

const (
	// MaxSide is the largest width or height of a variant, in pixels.
	MaxSide = 8192
	// MaxVariants is the most variants of a purpose.
	MaxVariants = 10
	// maxTerm is the longest name of a purpose or a variant.
	maxTerm = 64
)

// Variant is a smaller version of an image, and how it is made.
type Variant struct {
	Name string
	// Resize is fit, which keeps the whole image within Width and Height, or
	// fill, which covers them and cuts off the rest around the center. An image
	// is never enlarged.
	Resize string
	// Width and Height are in pixels. For fit, one of them may be zero.
	Width, Height int
	// Format is webp, avif, jpg or png.
	Format string
	// Quality is 1 to 100, or zero for imgproxy's own.
	Quality int
}

// problem says what is wrong with v, or nothing.
func (v Variant) problem() string {
	switch {
	case !ValidTerm(v.Name):
		return "A variant's name must be up to 64 letters, digits and ._-."
	case v.Resize != "fit" && v.Resize != "fill":
		return "The variant " + v.Name + " must resize by fit or fill."
	case v.Width < 0 || v.Width > MaxSide || v.Height < 0 || v.Height > MaxSide:
		return "The width and height of the variant " + v.Name + " must be up to 8192."
	case v.Resize == "fit" && v.Width == 0 && v.Height == 0:
		return "The variant " + v.Name + " needs a width or a height."
	case v.Resize == "fill" && (v.Width == 0 || v.Height == 0):
		return "The variant " + v.Name + " needs a width and a height to fill."
	case v.Format != "webp" && v.Format != "avif" && v.Format != "jpg" && v.Format != "png":
		return "The format of the variant " + v.Name + " must be webp, avif, jpg or png."
	case v.Quality < 0 || v.Quality > 100:
		return "The quality of the variant " + v.Name + " must be 1 to 100, or 0 for imgproxy's own."
	}
	return ""
}
