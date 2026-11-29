// Package pkt reads and writes FTN packets (FTS-0001 type 2 and its type
// 2+ and 2.2 variants) and the packed messages in them.
//
// Everything is kept as bytes: header fields, names, subjects and message
// text are not decoded or normalised, so a packet read and written again is
// byte-identical. Interpreting the bytes (character sets, kludges) is left
// to the caller.
//
// The reader is lenient where real software is (over-long names, missing
// packet terminators are reported but not fatal); Message.Validate applies
// the strict FTS-0001 limits to messages a program creates itself.
package pkt
