package manifest

import "fmt"

// ValidatePrepare checks the run.prepare of a service or a TensorBoard.
func ValidatePrepare(prepare [][]string) error {
	for i, command := range prepare {
		if len(command) == 0 || command[0] == "" {
			return fmt.Errorf("run.prepare[%d] is empty", i)
		}
	}
	return nil
}
