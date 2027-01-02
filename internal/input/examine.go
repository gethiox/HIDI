package input

import "github.com/gethiox/HIDI/internal/control"

// Examined is a device as the report for finding out why one is not
// recognised, or taken for something else, describes it. Every platform has a
// function that looks at all there is, also at what HIDI does not use, and
// says why.
type Examined struct {
	Name string
	// Hardware is the bus, vendor, product and version, as far as they are
	// known.
	Hardware control.HardwareID
	// Serial is the unique identifier of the device, often its Bluetooth
	// address, for finding its profile: it is not to be in a report.
	Serial string
	// Location is where the device is connected, as [control.DeviceInfo] has
	// it, for finding its lights.
	Location string
	// Connection says how the device is connected, such as "USB"; empty
	// where that is not known.
	Connection string
	// Type is what HIDI takes the device for, and Why says what makes it
	// that, or why it is of no use.
	Type control.DeviceType
	Why  string
	// Skipped says that HIDI leaves the device alone, whatever the profiles
	// say, and Err why it could not be opened.
	Skipped bool
	Err     error
	// Interfaces are the parts the system presents the device in.
	Interfaces []ExaminedInterface
}

// ExaminedInterface is one of the parts in which the system presents a device.
type ExaminedInterface struct {
	// Node is what the system calls it, such as "event5", and Name what it
	// calls itself. Either can be empty.
	Node, Name string
	// Type is what it would be by itself, and Why says what makes it that.
	Type control.DeviceType
	Why  string
	// Keys, Axes and Relative are what it has.
	Keys     []control.Code
	Axes     []ExaminedAxis
	Relative []control.Code
	// Notes are further facts the decision may depend on, one a line.
	Notes []string
}

// ExaminedAxis is an absolute axis: its range, if Ranged, and where it stood
// when it was looked at, if Placed.
type ExaminedAxis struct {
	Code     control.Code
	Ranged   bool
	Min, Max int
	Placed   bool
	At       int
}
