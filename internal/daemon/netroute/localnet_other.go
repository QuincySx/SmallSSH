//go:build !darwin

package netroute

func annotateLocalNetworkError(_ string, err error) error {
	return err
}
