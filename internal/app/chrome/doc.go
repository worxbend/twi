// Package chrome draws the shell's fixed chrome: the pill tab strip, the
// two-zone status bar, the rounded pane frame titles, the channel
// sidebar's rows and footer hint, the composer's input card, the keycap
// help bar and the theme page with its preview card, which draws a sample
// of the other pieces in the highlighted palette.
//
// Every renderer is a pure function of the values it is handed. The shell
// builds those values from its model once per frame, and its mouse hit
// tests ask the same layout functions where things were drawn, so the drawn
// geometry and the clickable geometry cannot drift apart.
//
// Chrome text never clips mid-word in silence: a strip that runs out of room
// drops whole segments by priority, and a label it has to shorten ends in
// Ellipsis. Colors come from theme.Tokens roles only. The package does not
// import internal/app.
package chrome
