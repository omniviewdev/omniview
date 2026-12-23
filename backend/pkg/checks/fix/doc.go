// Package fix offers the fixes of a finding and applies one that a person approves.
//
// An offer is made when it is asked for, of one judgement of the finding and of the action that the fix names, and its
// hash names all of that. An apply makes the offer again and refuses any other, runs the action through the actions hub,
// which previews and asks in the consent window, and makes the offer once more between the approval and the write.
//
// Only a window of the host is answered (admit). Nothing imports this package yet, which a test holds: the change that
// lets a window reach it adds its importer to that test.
package fix
