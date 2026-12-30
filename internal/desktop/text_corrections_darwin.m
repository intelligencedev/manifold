#import <Foundation/Foundation.h>

static NSArray<NSString *> *ManifoldTextCorrectionDefaultKeys(void) {
  return @[
    @"NSAutomaticSpellingCorrectionEnabled",
    @"NSAutomaticQuoteSubstitutionEnabled",
    @"NSAutomaticDashSubstitutionEnabled",
    @"NSAutomaticTextReplacementEnabled",
    @"NSAutomaticPeriodSubstitutionEnabled",
    @"NSAutomaticCapitalizationEnabled",
    @"NSAutomaticInlinePredictionEnabled",
    @"WebContinuousSpellCheckingEnabled",
    @"WebAutomaticSpellingCorrectionEnabled",
    @"WebGrammarCheckingEnabled",
    @"WebAutomaticQuoteSubstitutionEnabled",
    @"WebAutomaticDashSubstitutionEnabled",
    @"WebAutomaticTextReplacementEnabled",
    @"WebSmartInsertDeleteEnabled",
    @"WebAutomaticLinkDetectionEnabled",
  ];
}

void ManifoldDisableNativeTextCorrections(void) {
  @autoreleasepool {
    NSUserDefaults *defaults = [NSUserDefaults standardUserDefaults];
    for (NSString *key in ManifoldTextCorrectionDefaultKeys()) {
      [defaults setBool:NO forKey:key];
    }
  }
}

int ManifoldNativeTextCorrectionsDisabled(void) {
  @autoreleasepool {
    NSUserDefaults *defaults = [NSUserDefaults standardUserDefaults];
    for (NSString *key in ManifoldTextCorrectionDefaultKeys()) {
      if ([defaults objectForKey:key] == nil || [defaults boolForKey:key]) {
        return 0;
      }
    }
    return 1;
  }
}
